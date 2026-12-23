package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/readonly"
)

const (
	callTimeout = 5 * time.Second
	readTimeout = 20 * time.Second
	maxAnswer   = 8 << 20
	maxList     = 256 << 20
	// sample is how much of a file to read at each of two places.
	sample = 512 << 10
)

// A client talks to one app.
type client struct {
	app  app
	http http.Client
	// address says where the app's API is. It is asked once.
	address func(context.Context) (string, error)
	// proved is set once the app has accepted the key, and denied once it has refused it.
	proved, denied atomic.Bool

	// The key is found once, the first time something needs it.
	find  func(context.Context) foundKey
	once  sync.Once
	found foundKey
}

func (p planner) newClient(a app) *client {
	find := func(ctx context.Context) foundKey { return p.findKey(ctx, a) }
	var once sync.Once
	var at string
	var failed error
	address := func(ctx context.Context) (string, error) {
		once.Do(func() { at, failed = p.address(ctx, a) })
		return at, failed
	}
	return &client{app: a, address: address, find: find, http: http.Client{
		// A new transport, without a proxy: the app is on this machine.
		Transport:     readonly.Transport{Base: &http.Transport{MaxIdleConnsPerHost: 2, IdleConnTimeout: time.Second}},
		CheckRedirect: SameApp,
	}}
}

// A failure is a call that gave no usable answer.
type failure struct {
	reason string
	// refused means the app wants a key, or a better one.
	refused bool
	// unsent means Croft couldn't make the request, which says nothing about the app.
	unsent bool
	// status is the HTTP status, if there was one.
	status int
	// odd means something answered, but not the way Croft expected. That can be
	// the app with a setting Croft doesn't know, such as HTTPS.
	odd bool
}

// unclear returns the answer for a failure that doesn't show whether the app works.
func (f *failure) unclear(c *client) (answer, bool) {
	name, evidence := c.app.name, []string{f.reason}
	switch {
	case f.refused && c.app.pack.API.Header == "":
		return answer{status: pack.Unknown, say: name + " refused to answer Croft.", evidence: evidence}, true
	case f.refused && c.found.key == "":
		return answer{status: pack.Unknown, say: "Croft needs a key for " + name + ".", short: name + " needs an API key", needsKey: true, evidence: append(evidence, c.found.why...), fix: c.addKey()}, true
	case f.refused:
		return answer{status: pack.Unknown, say: name + " didn't accept Croft's key.", needsKey: true, evidence: evidence, fix: c.addKey()}, true
	case f.unsent:
		return answer{status: pack.Unknown, say: "Croft can't reach " + name + " to ask.", evidence: evidence}, true
	default:
		return answer{}, false
	}
}

func (c *client) key(ctx context.Context) foundKey {
	c.once.Do(func() { c.found = c.find(ctx) })
	return c.found
}

func (c *client) addKey() *Fix {
	return &Fix{Say: c.app.whereKey() + " Then give it to Croft.", Command: "croft key " + c.app.container.Name}
}

// whereKey says where a person finds the app's key.
func (a app) whereKey() string {
	if a.pack.API.Ask != "" {
		return a.pack.API.Ask
	}
	return "Copy the API key from " + a.name + "'s settings."
}

// ask sends a call and decodes the answer.
func (c *client) ask(ctx context.Context, call pack.Call) (any, *failure) {
	return c.askAbout(ctx, call, nil)
}

// askAbout is ask for a call with placeholders, which it fills from item.
func (c *client) askAbout(ctx context.Context, call pack.Call, item any) (any, *failure) {
	return c.askWith(ctx, call, item, func(*http.Request) {})
}

// askSettings is ask for a list of settings. An app that takes its key only
// from the address gets it here, because it shows them to nobody else.
func (c *client) askSettings(ctx context.Context, call pack.Call) (any, *failure) {
	return c.askWith(ctx, call, nil, func(r *http.Request) {
		if api := c.app.pack.API; api.Param != "" && !call.Open {
			query := r.URL.Query()
			query.Set(api.Param, c.key(ctx).key)
			r.URL.RawQuery = query.Encode()
		}
	})
}

// askWith is askAbout for a request that still changes.
func (c *client) askWith(ctx context.Context, call pack.Call, item any, change func(*http.Request)) (any, *failure) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	res, failed := c.openWith(ctx, call, item, change)
	if failed != nil {
		return nil, failed
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode == http.StatusNoContent {
		return nil, nil
	}
	if call.Redirect {
		to, err := res.Location()
		if err != nil {
			return nil, &failure{reason: "It didn't send Croft to another page.", odd: true}
		}
		return to.Path, nil
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer))
	if err != nil {
		return nil, &failure{reason: reason(err)}
	}
	if call.Text {
		return string(body), nil
	}
	var doc any
	numbers := json.NewDecoder(bytes.NewReader(body))
	numbers.UseNumber() // A large ID must not turn into 1e+06.
	if err := numbers.Decode(&doc); err != nil {
		return nil, &failure{reason: "Its answer isn't JSON."}
	}
	return doc, nil
}

// visit sends a call and hands over the entries of a list in the answer, one at
// a time. The list of every film can be far too long to hold in memory.
func (c *client) visit(ctx context.Context, call pack.Call, item any, each string, use func(any)) *failure {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	res, failed := c.open(ctx, call, item)
	if failed != nil {
		return failed
	}
	defer func() { _ = res.Body.Close() }()
	numbers := json.NewDecoder(io.LimitReader(res.Body, maxList))
	numbers.UseNumber()
	if err := entries(numbers, each, use); ctx.Err() != nil {
		return &failure{reason: reason(ctx.Err())}
	} else if errors.Is(err, errNoList) && call.None != nil {
		// The answer is short without its list, so it costs little to look again.
		doc, failed := c.askAbout(ctx, call, item)
		if failed == nil && test(call.None, doc) != yes {
			failed = &failure{reason: "There is no list in its answer.", odd: true}
		}
		return failed
	} else if err != nil {
		return &failure{reason: "Croft can't read the list in its answer.", odd: true}
	}
	return nil
}

var errNoList = errors.New("no list")

// entries reads a list from d. each is the path to the list in the answer, or
// "." if the whole answer is the list.
func entries(d *json.Decoder, each string, use func(any)) error {
	start, err := d.Token()
	if err != nil {
		return err
	}
	if each == "." {
		if start != json.Delim('[') {
			return errors.New("not a list")
		}
		for d.More() {
			var entry any
			if err := d.Decode(&entry); err != nil {
				return err
			}
			use(entry)
		}
		_, err := d.Token() // Without the end, the list was cut off.
		return err
	}
	if start != json.Delim('{') {
		return errors.New("not an object")
	}
	want, rest, deeper := strings.Cut(each, ".")
	if !deeper {
		rest = "."
	}
	for d.More() {
		name, err := d.Token()
		if err != nil {
			return err
		}
		if name == want {
			return entries(d, rest, use)
		}
		var other json.RawMessage
		if err := d.Decode(&other); err != nil {
			return err
		}
	}
	return errNoList
}

// open sends a call and returns an answer that is good so far.
func (c *client) open(ctx context.Context, call pack.Call, item any) (*http.Response, *failure) {
	return c.openWith(ctx, call, item, func(*http.Request) {})
}

func (c *client) openWith(ctx context.Context, call pack.Call, item any, change func(*http.Request)) (*http.Response, *failure) {
	res, failed := c.send(ctx, call, item, change)
	if failed != nil {
		return nil, failed
	}
	expected := res.StatusCode == http.StatusOK || call.Blank && res.StatusCode == http.StatusNoContent || slices.Contains(call.Faults, res.StatusCode) || call.Redirect && res.StatusCode >= 300 && res.StatusCode < 400
	if !expected {
		_ = res.Body.Close()
		failed := badStatus(res)
		if c.app.pack.API.Header != "" && !call.Open && c.key(ctx).key == "" && res.StatusCode == http.StatusBadRequest {
			failed.refused = true // Without a key, the request is a bad one.
		}
		if failed.refused {
			c.denied.Store(true)
		}
		return nil, failed
	}
	if !call.Open && res.StatusCode == http.StatusOK && c.key(ctx).key != "" {
		c.proved.Store(true)
	}
	return res, nil
}

func badStatus(res *http.Response) *failure {
	// Some apps send a caller without a good key to the page where a person logs in.
	to, err := res.Location()
	login := err == nil && res.StatusCode < 400 && path.Base(to.Path) == "login"
	return &failure{
		reason:  "It answered with HTTP status " + strconv.Itoa(res.StatusCode) + ".",
		status:  res.StatusCode,
		refused: res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden || login,
		odd:     res.StatusCode >= 300 && res.StatusCode < 500,
	}
}

// refuses reports whether the app turns callers away because of the name they
// call it by. Croft makes the same harmless call twice, and only the name differs.
func (c *client) refuses(ctx context.Context, name string) bool {
	names := c.app.pack.API.Names
	if names == nil {
		return false
	}
	call := c.app.pack.Calls[c.app.pack.Checks[0].Call]
	status := func(change func(*http.Request)) int {
		ctx, cancel := context.WithTimeout(ctx, callTimeout)
		defer cancel()
		res, failed := c.send(ctx, call, nil, change)
		if failed != nil {
			return 0
		}
		_ = res.Body.Close()
		return res.StatusCode
	}
	return status(func(r *http.Request) { r.Host = name }) == names.Refused &&
		status(func(*http.Request) {}) == http.StatusOK
}

// send makes one request. change can still alter it.
func (c *client) send(ctx context.Context, call pack.Call, item any, change func(*http.Request)) (*http.Response, *failure) {
	req, err := c.request(ctx, call, item)
	if err != nil {
		return nil, &failure{reason: err.Error(), unsent: true}
	}
	change(req)
	res, err := c.http.Do(req)
	if err != nil {
		var refused *net.OpError
		notHTTP := !errors.As(err, &refused) || refused.Op != "dial"
		return nil, &failure{reason: reason(err), odd: notHTTP && !errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil}
	}
	return res, nil
}

// request builds a request, if the pack says the call has no effect.
func (c *client) request(ctx context.Context, call pack.Call, item any) (*http.Request, error) {
	if call.Get == "" || call.Effect != pack.None {
		return nil, readonly.ErrNotGet
	}
	host, err := c.address(ctx)
	if err != nil {
		return nil, err
	}
	target, err := fillPath(call.Get, item)
	if err != nil {
		return nil, err
	}
	query := url.Values{}
	for name, value := range call.Query {
		filled, err := fillIn(value, item, func(text string) string { return text }) // Encode escapes it.
		if err != nil {
			return nil, err
		}
		query.Set(name, filled)
	}
	address := "http://" + host + target
	if len(query) > 0 {
		address += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, errors.New("the address isn't valid")
	}
	req.Host = c.app.calledBy()
	if !call.Text && !call.ReadsMedia {
		req.Header.Set("Accept", "application/json") // Some apps answer in XML unless they are asked.
	}
	if api := c.app.pack.API; api.Header != "" && !call.Open {
		if key := c.key(ctx).key; key != "" {
			req.Header.Set(api.Header, strings.ReplaceAll(api.Value, "{key}", key))
		}
	}
	return req, nil
}

// calledBy is the name to call an app by, or empty for its address.
func (a app) calledBy() string {
	if n := a.pack.API.Names; n != nil && n.Use != "" {
		return net.JoinHostPort(n.Use, strconv.Itoa(a.port))
	}
	return ""
}

// fillPath puts values from item into a request path, without letting them change its shape.
func fillPath(path string, item any) (string, error) { return fillIn(path, item, url.PathEscape) }

// fillIn puts values from item into a part of a request. escape keeps them from changing its shape.
func fillIn(part string, item any, escape func(string) string) (string, error) {
	var bad error
	filled := placeholder.ReplaceAllStringFunc(part, func(match string) string {
		text := first(item, match[1:len(match)-1])
		if text == "" || text == "." || text == ".." {
			bad = fmt.Errorf("there is no usable value for %s", match)
		}
		return escape(text)
	})
	return filled, bad
}

// readFile reads the start and the middle of a file.
func (c *client) readFile(ctx context.Context, call pack.Call, item any) *failure {
	size, failed := c.readAt(ctx, call, item, 0, sample)
	if failed == nil && size > sample {
		_, failed = c.readAt(ctx, call, item, size/2, sample)
	}
	return failed
}

// readAt reads length bytes and returns the size of the whole file.
func (c *client) readAt(ctx context.Context, call pack.Call, item any, offset, length int64) (int64, *failure) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	size, body, failed := c.openAt(ctx, call, item, offset, length)
	if failed != nil {
		return 0, failed
	}
	defer func() { _ = body.Close() }()
	want := min(length, size-offset)
	if got, err := io.Copy(io.Discard, body); err != nil || got < want {
		return 0, cutShort(got, want, offset)
	}
	return size, nil
}

func cutShort(got, want, offset int64) *failure {
	return &failure{reason: fmt.Sprintf("Only %d of %d bytes came back, starting at byte %d.", got, want, offset)}
}

// openAt asks for a part of a file, and returns the size of the whole file. The
// part ends after length bytes, also if the app sends more.
func (c *client) openAt(ctx context.Context, call pack.Call, item any, offset, length int64) (int64, io.ReadCloser, *failure) {
	res, failed := c.send(ctx, call, item, func(r *http.Request) {
		r.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", offset, offset+length-1))
	})
	if failed != nil {
		return 0, nil, failed
	}
	if res.StatusCode != http.StatusPartialContent {
		_ = res.Body.Close() // This also stops an app that sends the whole film.
		return 0, nil, badStatus(res)
	}
	_, total, _ := strings.Cut(res.Header.Get("Content-Range"), "/")
	size, err := strconv.ParseInt(total, 10, 64)
	if err != nil {
		_ = res.Body.Close()
		return 0, nil, &failure{reason: "It didn't say how big the file is."}
	}
	return size, beginning{io.LimitReader(res.Body, min(length, size-offset)), res.Body}, nil
}

// A beginning is the first bytes of an answer.
type beginning struct {
	io.Reader
	io.Closer
}

// reason describes a failed request without its address, which can hold private names.
func reason(err error) string {
	if e, ok := errors.AsType[*url.Error](err); ok {
		err = e.Err
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "It took too long to answer."
	}
	return err.Error()
}
