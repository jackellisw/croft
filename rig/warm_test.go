//go:build rig

package rig

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A start is fast after a warm up only if the mount still has it. So this
// counts what the provider gives away: the start after a restart comes from the
// provider, and the one after a warm up doesn't.
//
// Source, read 22 December 2026:
// https://github.com/jellyfin/jellyfin/blob/v12.4/Jellyfin.Api/Controllers/PlaystateController.cs
func TestWarmUp(t *testing.T) {
	v := streamers[1]
	s := newStack(t, "mnt/streams", "library/films/Rig Film (2020)", "config/infinidysk")
	s.vpn = vpn{"none", "none"}
	provider := serveNews(t)
	s.makeFilm(t)
	film, err := os.ReadFile(filepath.Join(s.dir, "media/film.mkv"))
	if err != nil {
		t.Fatal(err)
	}
	s.compose(t, "--profile", "usenet", "up", "--detach", "--no-deps", v.service)
	key := s.keyOf(t, v, v.query)
	const release = "Rig.Film.2020.720p.WEB-DL.x264-RIG"
	v.send(t, key, release, provider.post(release+".mkv", film))
	if err := os.Symlink(s.streamed(t, v.finished(t, key, release)), filepath.Join(s.dir, "library/films/Rig Film (2020)/Rig Film (2020).mkv")); err != nil {
		t.Fatal(err)
	}
	s.compose(t, "up", "--detach", "--no-deps", "jellyfin")
	s.setUpPlayback(t)

	person := signInAgain(t)
	var found struct{ Items []struct{ Id, Name string } }
	person.must(t, "GET", "/Items?Recursive=true&IncludeItemTypes=Movie&searchTerm=Rig", nil, &found)
	if len(found.Items) != 1 {
		t.Fatalf("Jellyfin has %+v", found.Items)
	}
	id := found.Items[0].Id
	// begin reads what a player asks for first, and returns how much of it came
	// from the provider.
	begin := func() int {
		t.Helper()
		before := provider.count()
		req, err := http.NewRequestWithContext(t.Context(), "GET", jellyfin+"/Videos/"+id+"/stream?static=true", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", person.login)
		req.Header.Set("Range", "bytes=0-1048575")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		if n, err := io.Copy(io.Discard, res.Body); err != nil || res.StatusCode != http.StatusPartialContent || n == 0 {
			t.Fatalf("read %d bytes, status %d, %v", n, res.StatusCode, err)
		}
		return provider.count() - before
	}
	// forget empties the caches of the mount.
	forget := func() {
		t.Helper()
		s.compose(t, "--profile", "usenet", "restart", v.service)
		eventually(t, "the film to come back", func() error {
			out, err := s.command("docker", "exec", "rig-jellyfin", "stat", "--dereference", "/library/films/Rig Film (2020)/Rig Film (2020).mkv")
			if err != nil {
				return fmt.Errorf("%w: %s", err, out)
			}
			return nil
		})
	}

	forget()
	if cold := begin(); cold == 0 {
		t.Fatal("the first start needed nothing from the provider, so this test can't show anything")
	}
	forget()

	p := s.opens(t)
	type answer struct {
		Shown, Can, On bool
		Line, Used     string
		Films          []struct {
			Title, Why string
			Ready      bool
		}
	}
	look := func(method, body string) (a answer) {
		t.Helper()
		code, text := p.ask(t, method, "/api/warm", p.address, body)
		if err := json.Unmarshal([]byte(text), &a); err != nil || code != 200 {
			t.Fatalf("got %d %s", code, text)
		}
		if strings.Contains(text, rigKey) || strings.Contains(text, rigUser) {
			t.Errorf("the answer holds something private: %s", text)
		}
		return a
	}
	if before := look("GET", ""); !before.Shown || !before.Can || before.On || len(before.Films) != 0 {
		t.Fatalf("before a yes, Croft says %+v", before)
	}
	if on := look("POST", `{"on":true,"limit":1}`); !on.On {
		t.Fatalf("switched on, Croft says %+v", on)
	}

	// Somebody watches half of the film. Croft reads nothing before they stop.
	quiet := provider.count()
	play := func(what string, second int) {
		t.Helper()
		person.must(t, "POST", "/Sessions/Playing"+what, object{"ItemId": id, "PositionTicks": second * 10_000_000}, nil)
	}
	play("", 25)
	for second := 26; second < 50; second += 3 {
		play("/Progress", 30)
		time.Sleep(3 * time.Second)
	}
	if now := provider.count(); now != quiet {
		t.Errorf("the provider gave away %d articles while the film played", now-quiet)
	}
	play("/Stopped", 30)
	eventually(t, "the warm up", func() error {
		a := look("GET", "")
		if len(a.Films) != 1 || !a.Films[0].Ready {
			return fmt.Errorf("croft says %+v", a)
		}
		if a.Films[0].Title != "Rig Film (2020)" || a.Films[0].Why != "You stopped at 0:30" || strings.HasPrefix(a.Used, "0 ") {
			t.Errorf("Croft says %+v", a)
		}
		return nil
	})
	if provider.count() == quiet {
		t.Error("Croft says that the film is ready, and nothing came from the provider")
	}
	if again := begin(); again != 0 {
		t.Errorf("after the warm up, the start needed %d articles from the provider, want none", again)
	}
	if t.Failed() {
		return
	}

	// A restart empties the cache, so the film isn't ready any more.
	forget()
	within(t, 4*time.Minute, "Croft to see the restart", func() error {
		if a := look("GET", ""); len(a.Films) != 1 || a.Films[0].Ready {
			return errors.New("it still says ready")
		}
		return nil
	})
}

// signInAgain is a player that somebody uses.
func signInAgain(t *testing.T) service {
	t.Helper()
	player := service{url: jellyfin, header: "Authorization", login: `MediaBrowser Client="Rig player", Device="Rig TV", DeviceId="rig-tv", Version="1"`}
	var session struct{ AccessToken string }
	player.must(t, "POST", "/Users/AuthenticateByName", map[string]string{"Username": rigUser, "Pw": rigPassword}, &session)
	player.login += fmt.Sprintf(`, Token="%s"`, session.AccessToken)
	return player
}
