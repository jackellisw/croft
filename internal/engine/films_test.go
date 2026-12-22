package engine_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
)

func TestFilms(t *testing.T) {
	tests := []struct {
		name   string
		change func(*chain)
		want   []string
		why    string
	}{
		{
			name: "the newest first",
			want: []string{"Second Film 2002 true 2026-12-20", "Odd Film 2001 true 2026-12-19", "Later Film 2005 false none"},
		},
		{name: "a wrong key", change: func(c *chain) { c.keeper.key = "wrong" }, why: "Keeper didn't accept Croft's key."},
		{name: "no answer", change: func(c *chain) { c.keeper.noApp = true }, why: "Croft didn't get an answer from Keeper."},
		{name: "it isn't running", change: func(c *chain) {
			c.player.containers[len(c.player.containers)-1]["State"] = object{}
		}, why: "Keeper isn't running."},
		{name: "no film manager", change: func(c *chain) {
			c.player.containers = c.player.containers[:len(c.player.containers)-1]
		}, why: "Croft found no app here that keeps a list of films."},
		{name: "no films yet", change: func(c *chain) { c.keeper.answers["/films"] = "[]" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newChain()
			c.keeper.answers["/films"] = `[
				{"number":1,"title":"Odd\u001b Film","year":2001,"file":{"path":"/library/b.mkv"},"since":"2026-12-19T10:00:00Z"},
				{"number":5,"title":"Later Film","year":2005,"since":"0001-01-01T00:00:00Z"},
				{"number":2,"title":"Second Film","year":2002,"file":{"path":"/library/a.mkv"},"since":"2026-12-20T10:00:00+01:00"}]`
			if tt.change != nil {
				tt.change(c)
			}
			films, why, err := engine.Films(t.Context(), c.config(t))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, f := range films {
				added := "none"
				if !f.Added.IsZero() {
					added = f.Added.Format("2006-01-02")
				}
				got = append(got, fmt.Sprintf("%s %d %t %s", f.Title, f.Year, f.Here, added))
			}
			if !slices.Equal(got, tt.want) || why != tt.why {
				t.Errorf("got %q and %q, want %q and %q", got, why, tt.want, tt.why)
			}
			if calls := c.keeper.calls; len(calls) > 1 || len(calls) == 1 && calls[0] != "GET /films" {
				t.Errorf("Croft asked for %q", calls)
			}
			if calls := slices.Concat(c.desk.calls, c.player.calls); len(calls) > 0 {
				t.Errorf("Croft asked other apps for %q", calls)
			}
		})
	}
}

// A large library must not fill the page.
func TestFilmsOfALargeLibrary(t *testing.T) {
	c := newChain()
	var all []string
	for i := range 1200 {
		all = append(all, fmt.Sprintf(`{"number":%d,"title":"Film %d","year":2000,"since":"2026-01-01T%02d:%02d:%02dZ"}`, i+1, i, i/3600, i/60%60, i%60))
	}
	c.keeper.answers["/films"] = "[" + strings.Join(all, ",") + "]"
	films, _, err := engine.Films(t.Context(), c.config(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(films) != 500 || films[0].Title != "Film 1199" {
		t.Errorf("got %d films, and the first is %+v", len(films), films[0])
	}
}
