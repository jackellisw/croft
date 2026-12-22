// Package readonly stops Croft from sending requests that could change something.
package readonly

import (
	"errors"
	"net/http"
)

// ErrNotGet is returned for any request that isn't a GET.
var ErrNotGet = errors.New("this version of Croft only sends GET requests")

// Transport passes GET requests to Base and refuses everything else.
// Every HTTP client in Croft uses it. See docs/decisions/0001-read-only-first-release.md.
type Transport struct {
	Base http.RoundTripper
}

// RoundTrip implements http.RoundTripper.
func (t Transport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method != http.MethodGet {
		if r.Body != nil {
			_ = r.Body.Close()
		}
		return nil, ErrNotGet
	}
	return t.Base.RoundTrip(r)
}
