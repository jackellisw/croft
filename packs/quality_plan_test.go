package packs_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/desk"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

// allPacks are the real ones.
func allPacks(t *testing.T) []pack.Pack {
	t.Helper()
	all, err := packs.All()
	if err != nil {
		t.Fatal(err)
	}
	return all
}

// built is a stack that runs already, read back from its Compose file.
func built(t *testing.T, apps, quality string, typed map[string]string) setup.Stack {
	t.Helper()
	all := allPacks(t)
	stack, err := setup.New(setup.Wanted{Folder: "/srv/media", User: "1000:1000", Timezone: "Europe/London", Apps: strings.Split(apps, ", "), Quality: quality}, all)
	if err != nil {
		t.Fatal(err)
	}
	if err := stack.Take(typed, nil); err != nil {
		t.Fatal(err)
	}
	stack.Settle(nil, setup.Now{})
	text, err := stack.Compose()
	if err != nil {
		t.Fatal(err)
	}
	old, err := setup.Written(text, all)
	if err != nil {
		t.Fatal(err)
	}
	return old
}

// picks returns the names of the profiles that a plan prefers, by the app that gets one.
func picks(work setup.Work) map[string]string {
	found := map[string]string{}
	for _, step := range work.Steps {
		if step.Entry != nil && step.Entry.Look != nil {
			found[step.Entry.What] = step.Entry.Look.Only[0].Is.(string)
		}
	}
	return found
}

func shares(work setup.Work) (names []string) {
	for _, step := range work.Steps {
		if step.Do == engine.ShareQuality {
			names = append(names, step.Entry.What)
		}
	}
	return names
}

// An app that comes later gets the profile of the stack, but Croft can't sign in
// to Profilarr without the person.
func TestQualityOfALaterApp(t *testing.T) {
	t.Parallel()
	s := &sharer{freshStack: &freshStack{}}
	old := built(t, "seerr, radarr, prowlarr, sabnzbd, jellyfin, profilarr", "lighter", firstTyped())
	more := []string{"seerr", "radarr", "sonarr", "prowlarr", "sabnzbd", "jellyfin", "profilarr"}
	next, err := old.With(more, "", allPacks(t))
	if err != nil {
		t.Fatal(err)
	}
	work, left := s.plan(t, next, nil, &old)
	if got := picks(work)["Sonarr"]; got != "2160p Balanced" {
		t.Errorf("Seerr would pick %q", got)
	}
	if len(shares(work)) > 0 || !slices.Contains(left, "Connect Sonarr in Profilarr, or it keeps its own quality profiles.") {
		t.Errorf("Croft leaves %q", left)
	}

	// With the login, Croft does that too, and leaves Radarr alone.
	if next, err = old.With(more, "", allPacks(t)); err != nil {
		t.Fatal(err)
	}
	work, left = s.plan(t, next, firstTyped(), &old)
	if got := shares(work); !slices.Equal(got, []string{"Sonarr"}) || strings.Contains(strings.Join(left, " "), "Profilarr") || !strings.Contains(work.Undo, "Quality profiles that an app got from Profilarr stay in it.") {
		t.Errorf("Croft would connect %q, leaves %q, and says %q", got, left, work.Undo)
	}

	// Another quality is only for what comes now.
	if next, err = old.Choosing("small").With(more, "", allPacks(t)); err != nil {
		t.Fatal(err)
	}
	if work, _ = s.plan(t, next, nil, &old); picks(work)["Sonarr"] != "1080p Balanced" || !strings.Contains(work.Say, "The new quality is only for what Croft adds from now on.") {
		t.Errorf("Seerr would pick %v, and Croft says %q", picks(work), work.Say)
	}
}

// Profilarr still knows an app that is gone, and only the person can sign in there.
func TestQualityOfAnAppThatGoes(t *testing.T) {
	t.Parallel()
	s := &sharer{freshStack: &freshStack{}}
	old := built(t, "radarr, sonarr, prowlarr, sabnzbd, jellyfin, profilarr", "best", firstTyped())
	next, err := old.With([]string{"radarr", "prowlarr", "sabnzbd", "jellyfin", "profilarr"}, "", allPacks(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, left := s.plan(t, next, nil, &old); !slices.Contains(left, "Remove Sonarr in Profilarr too.") {
		t.Errorf("Croft leaves %q", left)
	}
	// Without Profilarr, there is no choice left to keep.
	if next, err = old.With([]string{"radarr", "sonarr", "prowlarr", "sabnzbd", "jellyfin"}, "", allPacks(t)); err != nil {
		t.Fatal(err)
	}
	if _, left := s.plan(t, next, nil, &old); strings.Contains(strings.Join(left, " "), "Profilarr") {
		t.Errorf("Croft leaves %q", left)
	}
}

func TestQualityInAList(t *testing.T) {
	t.Parallel()
	read := func(apps, quality string) error {
		_, err := setup.Read([]byte("format: 1\nfolder: /srv/media\nuser: \"1000:1000\"\ntimezone: Europe/London\napps: ["+apps+"]\nquality: "+quality+"\n"), allPacks(t))
		return err
	}
	if err := read("radarr, prowlarr, sabnzbd, profilarr", "small"); err != nil {
		t.Error(err)
	}
	if err := read("radarr, prowlarr, sabnzbd, profilarr", "huge"); err == nil || err.Error() != "quality must be one of best, lighter, small" {
		t.Errorf("got %v", err)
	}
	if err := read("radarr, prowlarr, sabnzbd", "small"); err == nil || err.Error() != "quality needs one of these apps: profilarr" {
		t.Errorf("got %v", err)
	}
}

// A person who picks a quality on the page gets the app that brings it about. One
// who picks nothing gets no app that they didn't ask for.
func TestQualityBringsItsApp(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct{ apps, quality, want, picks string }{
		"nothing picked":        {"radarr sabnzbd", "", "radarr sabnzbd", ""},
		"a pick":                {"radarr sabnzbd", "best", "radarr sabnzbd profilarr", "best"},
		"a pick with the app":   {"profilarr sonarr sabnzbd", "small", "profilarr sonarr sabnzbd", "small"},
		"nobody who can use it": {"jellyfin", "best", "jellyfin", ""},
	} {
		apps, quality := setup.WithQuality(strings.Fields(tt.apps), tt.quality, allPacks(t))
		if strings.Join(apps, " ") != tt.want || quality != tt.picks {
			t.Errorf("%s: got %q with %q", name, apps, quality)
		}
	}
}

func TestQualityQuestion(t *testing.T) {
	t.Parallel()
	q := desk.Quality(allPacks(t))
	if q == nil || q.App != "profilarr" || !slices.Equal(q.For, []string{"radarr", "sonarr"}) || len(q.Choices) != 3 || !q.Choices[0].Usual || q.Choices[0].ID != "best" {
		t.Fatalf("the question is %+v", q)
	}
	for _, c := range q.Choices {
		if len(strings.Fields(c.Name)) > 8 || strings.Count(c.Say, ".") != 1 {
			t.Errorf("%q and %q are too long for the page", c.Name, c.Say)
		}
	}
	if desk.Quality(nil) != nil {
		t.Error("there is a question without an app")
	}
	// What Croft sends is every profile that a person can pick.
	for _, p := range allPacks(t) {
		if p.Quality == nil {
			continue
		}
		var sent []string
		for _, one := range p.Calls[p.Quality.Parts[0].Save].Body["selections"].([]any) {
			sent = append(sent, one.(map[string]any)["profileName"].(string))
		}
		for _, c := range p.Quality.Choices {
			if !slices.Contains(sent, c.Profile) {
				t.Errorf("%s never sends %s", p.Name, c.Profile)
			}
		}
	}
}
