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
		Transport: readonly.Transport{Base: &http.Transport{MaxIdleConnsPerHost: 2, IdleConnTimeout: time.Second}},
		CheckRedirect: func(next *http.Request, before []*http.Request) error {
			// An app behind a proxy can add a folder to its address, and sends
			// Croft there. Any other redirect could send the key somewhere else.
			first := before[0].URL
			if len(before) == 1 && next.URL.Scheme == first.Scheme && next.URL.Host == first.Host && strings.HasSuffix(next.URL.Path, first.Path) {
				return nil
			}
			return http.ErrUseLastResponse
		},
	}}
}

// A failure is a call that gave no usable answer.
type failure struct {
	reason string
	// refused means the app wants a key, or a better one.
	refused bool
	// unsent means Croft couldn't make the request, which says nothing about the app.
	unsent bool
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
		return answer{status: pack.Unknown, say: "Croft needs a key for " + name + ".", evidence: append(evidence, c.found.why...), fix: c.addKey()}, true
	case f.refused:
		return answer{status: pack.Unknown, say: name + " didn't accept Croft's key.", evidence: evidence, fix: c.addKey()}, true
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
	ask := c.app.pack.API.Ask
	if ask == "" {
		ask = "Copy the API key from " + c.app.name + "'s settings."
	}
	return &Fix{Say: ask + " Then give it to Croft.", Command: "croft key " + c.app.container.Name}
}

// ask sends a call and decodes the answer.
func (c *client) ask(ctx context.Context, call pack.Call) (any, *failure) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	res, failed := c.send(ctx, call, nil, "")
	if failed != nil {
		return nil, failed
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		failed := badStatus(res)
		if failed.refused {
			c.denied.Store(true)
		}
		return nil, failed
	}
	if !call.Open && c.key(ctx).key != "" {
		c.proved.Store(true)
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

func badStatus(res *http.Response) *failure {
	return &failure{
		reason:  "It answered with HTTP status " + strconv.Itoa(res.StatusCode) + ".",
		refused: res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden,
		odd:     res.StatusCode >= 300 && res.StatusCode < 500,
	}
}

// send makes one request.
func (c *client) send(ctx context.Context, call pack.Call, item any, byteRange string) (*http.Response, *failure) {
	req, err := c.request(ctx, call, item)
	if err != nil {
		return nil, &failure{reason: err.Error(), unsent: true}
	}
	if byteRange != "" {
		req.Header.Set("Range", byteRange)
	}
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
		query.Set(name, value)
	}
	address := "http://" + host + target
	if len(query) > 0 {
		address += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, errors.New("the address isn't valid")
	}
	if api := c.app.pack.API; api.Header != "" && !call.Open {
		if key := c.key(ctx).key; key != "" {
			req.Header.Set(api.Header, strings.ReplaceAll(api.Value, "{key}", key))
		}
	}
	return req, nil
}

// fillPath puts values from item into a request path, without letting them change its shape.
func fillPath(path string, item any) (string, error) {
	var bad error
	filled := placeholder.ReplaceAllStringFunc(path, func(match string) string {
		value, ok := lookup(item, match[1:len(match)-1])
		text := fmt.Sprint(value)
		if !ok || text == "" || text == "." || text == ".." {
			bad = fmt.Errorf("there is no usable value for %s", match)
		}
		return url.PathEscape(text)
	})
	return filled, bad
}

// readFile reads the start and the middle of a file.
func (c *client) readFile(ctx context.Context, call pack.Call, item any) *failure {
	size, failed := c.readAt(ctx, call, item, 0)
	if failed == nil && size > sample {
		_, failed = c.readAt(ctx, call, item, size/2)
	}
	return failed
}

// readAt reads one sample and returns the size of the whole file.
func (c *client) readAt(ctx context.Context, call pack.Call, item any, offset int64) (int64, *failure) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	res, failed := c.send(ctx, call, item, fmt.Sprintf("bytes=%d-%d", offset, offset+sample-1))
	if failed != nil {
		return 0, failed
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusPartialContent {
		return 0, badStatus(res)
	}
	_, total, _ := strings.Cut(res.Header.Get("Content-Range"), "/")
	size, err := strconv.ParseInt(total, 10, 64)
	if err != nil {
		return 0, &failure{reason: "It didn't say how big the file is."}
	}
	want := min(sample, size-offset)
	got, err := io.Copy(io.Discard, io.LimitReader(res.Body, want))
	if err != nil || got < want {
		return 0, &failure{reason: fmt.Sprintf("Only %d of %d bytes came back, starting at byte %d.", got, want, offset)}
	}
	return size, nil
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
