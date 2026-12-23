//go:build rig

package rig

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// signedIn is an app with the name and the password in each call.
func signedIn(address, name, password string) service {
	return service{url: address, header: "Authorization", login: "Basic " + base64.StdEncoding.EncodeToString([]byte(name+":"+password))}
}

// feedOf asks one of the apps without an API for its feed, as somebody. It
// answers 401 to a login that doesn't work.
func feedOf(t *testing.T, address, name, password string) int {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, address+"/opds", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.SetBasicAuth(name, password)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	return res.StatusCode
}

// Somebody types one login on the page, and never opens an app until Croft is
// done. Then that login opens every app for books, comics and audiobooks, and what
// was in the folders before is in each library.
//
// Nobody has run this yet.
func TestReadersReady(t *testing.T) {
	const komgaName = rigUser + "@croft.invalid"
	for _, tt := range []struct {
		apps  []string
		ready func(t *testing.T)
	}{
		{[]string{"audiobookshelf", "kavita", "komga", "navidrome", "calibre-web"}, func(t *testing.T) {
			books := service{url: "http://127.0.0.1:13378"}
			var session struct{ User struct{ AccessToken string } }
			books.must(t, "POST", "/login", object{"username": rigUser, "password": rigPassword}, &session)
			books.header, books.login = "Authorization", "Bearer "+session.User.AccessToken
			var shelves struct{ Libraries []struct{ ID string } }
			books.must(t, "GET", "/api/libraries", nil, &shelves)
			if len(shelves.Libraries) != 1 {
				t.Fatalf("Audiobookshelf has %d libraries", len(shelves.Libraries))
			}
			eventually(t, "Audiobookshelf to find the book", func() error {
				var found struct{ Total int }
				err := books.call(t, "GET", "/api/libraries/"+shelves.Libraries[0].ID+"/items", nil, &found)
				if err == nil && found.Total != 1 {
					err = fmt.Errorf("found %d books", found.Total)
				}
				return err
			})

			kavita := service{url: "http://127.0.0.1:5000/api"}
			var token struct{ Token string }
			kavita.must(t, "POST", "/account/login", object{"username": rigUser, "password": rigPassword}, &token)
			kavita.header, kavita.login = "Authorization", "Bearer "+token.Token
			eventually(t, "Kavita to find the book and the comic", func() error {
				var found struct{ Series []struct{ Name string } }
				err := kavita.call(t, "GET", "/search/search?queryString=Rig", nil, &found)
				if err == nil && len(found.Series) != 2 {
					err = fmt.Errorf("found %+v", found.Series)
				}
				return err
			})

			komga := signedIn("http://127.0.0.1:25600/api", komgaName, rigPassword)
			eventually(t, "Komga to find the comic", func() error {
				var found struct{ Content []struct{ ID string } }
				err := komga.call(t, "GET", "/v1/books", nil, &found)
				if err == nil && len(found.Content) != 1 {
					err = fmt.Errorf("found %d comics", len(found.Content))
				}
				return err
			})

			music := service{url: "http://127.0.0.1:4533"}
			music.must(t, "POST", "/auth/login", object{"username": rigUser, "password": rigPassword}, nil)
			calibreReady(t, "http://127.0.0.1:8083")
		}},
		{[]string{"calibre-web-automated"}, func(t *testing.T) { calibreReady(t, "http://127.0.0.1:8083") }},
	} {
		t.Run(tt.apps[len(tt.apps)-1], func(t *testing.T) {
			s, _ := building(t)
			s.must(t, "go", "build", "-o", s.croft, "../cmd/croft")
			s.setPassword(t)
			p := s.opens(t)
			folder := s.dir + "/media/readers"
			makeBooks(t, folder+"/data/library")
			s.takesDown(t, folder)
			p.carriesOut(t, p.planFor(t, object{"kind": "setup", "setup": object{
				"folder": folder, "apps": append([]string{"jellyfin"}, tt.apps...),
				"typed": object{"login.name": rigUser, "login.password": rigPassword},
			}}))
			_, job := p.ask(t, "GET", "/api/job", "", "")
			for _, left := range []string{"another login", "to make your account", "admin123", "didn't"} {
				if strings.Contains(job, left) {
					t.Errorf("Croft says %q: %s", left, job)
				}
			}
			s.keepsNoPassword(t, folder, job)
			tt.ready(t)

			var there []string
			for _, a := range shelves {
				for _, id := range tt.apps {
					if a.id == id {
						check, _, _ := a.library()
						there = append(there, "croft-"+id+"/"+check)
					}
				}
			}
			s.expect(t, "the apps to see their libraries", there, nil)

			// The same again adds nothing and breaks nothing.
			if out, err := s.terminal(rigCroftPassword+"\n", "setup", folder+"/croft.yaml"); err != nil {
				t.Errorf("croft setup for the second time: %v\n%s", err, out)
			}
			tt.ready(t)
			p.does(t, "undo", "")
			s.allGone(t)
		})
	}
}

// calibreReady makes sure that only the person's login opens the app.
func calibreReady(t *testing.T, address string) {
	t.Helper()
	for _, who := range []struct {
		name, password string
		want           int
	}{{rigUser, rigPassword, http.StatusOK}, {"admin", "admin123", http.StatusUnauthorized}, {rigUser, "admin123", http.StatusUnauthorized}} {
		if got := feedOf(t, address, who.name, who.password); got != who.want {
			t.Errorf("%s answers %s with %d, want %d", address, who.name, got, who.want)
		}
	}
}
