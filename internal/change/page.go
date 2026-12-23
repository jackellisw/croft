package change

import (
	"context"
	"io"
	"net/http"
	"net/url"

	"github.com/jackellisw/croft/internal/engine"
)

// page makes a call of an app's own page. Such an app takes a form only if it
// comes from its own address, so that no other site can send one.
func (v *visit) page(ctx context.Context, door engine.Door, r engine.Request, body []byte) (status int, answer any, said string, err error) {
	if body, err = engine.PageForm(body); err != nil {
		return 0, nil, "", err
	}
	address := v.app + r.Path
	req, err := newRequest(ctx, door, r.Method, address, body)
	if err != nil {
		return 0, nil, "", err
	}
	req.Header.Set("Accept", "application/json")
	if r.Method != http.MethodGet {
		at, err := url.Parse(address)
		if err != nil {
			return 0, nil, "", err
		}
		host := at.Host
		if door.Host != "" {
			host = door.Host
		}
		req.Header.Set("Origin", at.Scheme+"://"+host)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-Sveltekit-Action", "true")
	}
	res, err := do(v.client, req)
	if err != nil {
		return 0, nil, "", err
	}
	defer func() { _ = res.Body.Close() }()
	v.keepCookie(res)
	if !good(res.StatusCode) {
		return res.StatusCode, nil, complaint(res.Body, v.hide...), nil
	}
	text, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer))
	if err != nil {
		return 0, nil, "", err
	}
	if status, answer, err = engine.PageAnswer(text); err != nil {
		return 0, nil, "", err
	}
	if !good(status) {
		return status, nil, about(answer, v.hide...), nil
	}
	return status, answer, "", nil
}

// keepCookie takes the cookie that an app gives somebody who signs in.
func (v *visit) keepCookie(res *http.Response) {
	if v.e.Login == nil || v.e.Login.Cookie == "" {
		return
	}
	for _, c := range res.Cookies() {
		if c.Name == v.e.Login.Cookie && c.Value != "" {
			v.cookie, v.hide = c.Value, append(v.hide, c.Value)
		}
	}
}
