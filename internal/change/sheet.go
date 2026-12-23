package change

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// sheet sends back the form of one of the app's pages, with only the fields in
// body changed. The app knows Croft by the cookie from an earlier form. It often
// answers a form with another page, so the caller has to look whether it worked.
func (v *visit) sheet(ctx context.Context, door engine.Door, r engine.Request, body []byte) (status int, said string, err error) {
	if v.browser == nil {
		jar, err := cookiejar.New(nil)
		if err != nil {
			return 0, "", err
		}
		v.browser = &http.Client{Transport: v.client.Transport, CheckRedirect: v.client.CheckRedirect, Jar: jar}
	}
	page, err := v.shows(ctx, door, r.Sheet)
	if err != nil {
		return 0, "", err
	}
	form, err := engine.SheetForm(page, body)
	if err != nil {
		return 0, "", fmt.Errorf("croft can't use the page %s of %s: %w", r.Sheet, v.e.App, err)
	}
	req, err := newRequest(ctx, door, r.Method, v.app+r.Path, form)
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := do(*v.browser, req)
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode >= 300 && res.StatusCode < 400 {
		return http.StatusOK, "", nil // A browser would now show another page.
	}
	if !good(res.StatusCode) {
		return res.StatusCode, complaint(res.Body, v.hide...), nil
	}
	return res.StatusCode, "", nil
}

// shows reads a page with a form.
func (v *visit) shows(ctx context.Context, door engine.Door, path string) ([]byte, error) {
	req, err := newRequest(ctx, door, http.MethodGet, v.app+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "text/html")
	res, err := do(*v.browser, req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s doesn't show Croft its page %s, and answered with HTTP status %d", v.e.App, path, res.StatusCode)
	}
	return io.ReadAll(io.LimitReader(res.Body, maxAnswer))
}

// extras are the headers of a request, with what the person typed.
func (v *visit) extras(r engine.Request) (map[string]string, error) {
	all := map[string]string{}
	for name, text := range r.Headers {
		value, err := v.typed(text)
		if err != nil {
			return nil, err
		}
		if all[name], err = inHeader(value); err != nil {
			return nil, refused{fmt.Errorf("%s can't take a login with these characters. Choose others", v.e.App)}
		}
	}
	if r.Basic != nil {
		name, err := v.typed(r.Basic.Name)
		if err != nil {
			return nil, err
		}
		password, err := v.typed(r.Basic.Password)
		if err != nil {
			return nil, err
		}
		all["Authorization"] = basicAuth(pack.Basic{Name: name, Password: password})
		v.hide = append(v.hide, all["Authorization"])
	}
	return all, nil
}

func (v *visit) typed(text string) (string, error) {
	quoted, err := json.Marshal(text)
	if err != nil {
		return "", err
	}
	filled, err := v.e.Fill(quoted, v.c.Typed, nil)
	if err != nil {
		return "", refused{err}
	}
	var value string
	return value, json.Unmarshal(filled, &value)
}

// inHeader writes a text the way that servers read a header, with one byte for
// each character. See https://www.rfc-editor.org/rfc/rfc9110#section-5.5.
func inHeader(text string) (string, error) {
	var bytes []byte
	for _, r := range text {
		if r > 0xff {
			return "", fmt.Errorf("%q can't go in a header", r)
		}
		bytes = append(bytes, byte(r)) //nolint:gosec // It fits, as the line above checks.
	}
	return string(bytes), nil
}

// basicAuth is a header as in https://www.rfc-editor.org/rfc/rfc7617#section-2.
func basicAuth(as pack.Basic) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(as.Name+":"+as.Password))
}
