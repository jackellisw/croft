package web_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/desk"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/internal/signin"
	"github.com/jackellisw/croft/packs"
)

// A combination is what a person can choose about where files come from, and the
// apps that the page then asks for. The page's own test reads the same list, so
// neither side can change alone.
type combination struct {
	From     string   `json:"from"`
	Kinds    []string `json:"kinds"`
	Torrents string   `json:"torrents,omitempty"`
	// Scrapers and Sites are there if the person picks every scraper that the page
	// offers. Sites are those that somebody else runs.
	Scrapers []string `json:"scrapers,omitempty"`
	Sites    []string `json:"sites,omitempty"`
	Apps     []string `json:"apps"`
}

// offers are the apps that the page knows about.
type offers []api.Choice

// usual is the app that the page suggests for a job, out of those that pass the test.
func (o offers) usual(job pack.Job, fits func(api.Choice) bool) string {
	found := slices.Clone(o)
	found = slices.DeleteFunc(found, func(c api.Choice) bool { return c.Job != string(job) || !fits(c) })
	slices.SortStableFunc(found, func(a, b api.Choice) int {
		rank := func(c api.Choice) int {
			switch {
			case c.Usual:
				return 0
			case c.Say != "":
				return 1
			}
			return 2
		}
		return rank(a) - rank(b)
	})
	return found[0].ID
}

func (o offers) of(source pack.Source) string {
	return o.usual(pack.DownloadClient, func(c api.Choice) bool { return c.Source == string(source) })
}

// appsFor lists what belongs together.
func (o offers) appsFor(from string, kinds []string, torrents api.Choice) []string {
	any := func(api.Choice) bool { return true }
	apps := []string{o.usual(pack.IndexerManager, any)}
	add := func(jobs ...pack.Job) {
		for _, job := range jobs {
			apps = append(apps, o.usual(job, any))
		}
	}
	books, shares := slices.Contains(kinds, "books"), torrents.Source == string(pack.Torrents)
	streams := slices.Contains(kinds, "films") || slices.Contains(kinds, "music")
	if slices.Contains(kinds, "films") {
		add(pack.MediaServer, pack.RequestManager, pack.FilmManager, pack.SeriesManager, pack.Subtitles)
	}
	if slices.Contains(kinds, "music") {
		add(pack.MusicServer, pack.MusicManager)
	}
	if books {
		add(pack.BookServer, pack.BookManager)
	}
	if from != "torrents" {
		if streams && torrents.Also == "" {
			apps = append(apps, o.of(pack.UsenetStreamed))
		}
		if books { // The apps for books can't open what is streamed.
			apps = append(apps, o.of(pack.UsenetDownloaded))
		}
	}
	if from != "usenet" {
		apps = append(apps, torrents.ID)
		if !shares {
			add(pack.Scraper)
		}
		if !shares && books && from == "torrents" {
			apps, shares = append(apps, o.of(pack.Torrents)), true
		}
		if shares {
			add(pack.VPN)
		}
	}
	slices.Sort(apps)
	return apps
}

// everyScraper is c with all the scrapers that suit it, and not just the usual one.
func (o offers) everyScraper(c combination, known pack.Known) combination {
	films, usual := slices.Contains(c.Kinds, "films"), o.usual(pack.Scraper, func(api.Choice) bool { return true })
	c.Apps = slices.DeleteFunc(slices.Clone(c.Apps), func(id string) bool { return id == usual })
	for _, a := range o {
		if a.Job == string(pack.Scraper) && (films || !a.OnlyFilms) {
			c.Scrapers = append(c.Scrapers, a.ID)
		}
	}
	for _, s := range known[pack.ScraperSite] {
		if films || !s.OnlyFilms {
			c.Sites = append(c.Sites, s.ID)
		}
	}
	c.Apps = append(c.Apps, c.Scrapers...)
	slices.Sort(c.Apps)
	return c
}

// Whatever a person chooses, Croft has a plan for it once the accounts are typed.
func TestEveryCombination(t *testing.T) {
	all, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	known, err := pack.LoadKnown(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	apps, _ := desk.Offers(all, nil, func(pack.Pack) bool { return false })
	var list []combination
	for _, from := range []string{"usenet", "torrents", "both"} {
		for _, kinds := range [][]string{{"films"}, {"music"}, {"books"}, {"films", "music"}, {"films", "books"}, {"music", "books"}, {"films", "music", "books"}} {
			clients := []api.Choice{{}}
			if from != "usenet" {
				clients = slices.DeleteFunc(slices.Clone(apps), func(c api.Choice) bool {
					streams := c.Source == string(pack.Debrid)
					return c.Job != string(pack.DownloadClient) || c.Source != string(pack.Torrents) && !streams ||
						streams && slices.Equal(kinds, []string{"books"}) || c.Alone && c.Also == "" && from == "both"
				})
			}
			for _, client := range clients {
				c := combination{From: from, Kinds: kinds, Torrents: client.ID, Apps: offers(apps).appsFor(from, kinds, client)}
				both := []combination{c}
				if client.Source == string(pack.Debrid) {
					both = append(both, offers(apps).everyScraper(c, known))
				}
				for _, c := range both {
					list = append(list, c)
					t.Run(strings.Join(slices.Concat([]string{from, client.ID}, kinds, c.Scrapers), " "), func(t *testing.T) { plans(t, all, known, c) })
				}
			}
		}
	}
	compare(t, "combinations", list)
}

// plans makes sure that Croft can plan the stack, and that nothing is left to ask.
func plans(t *testing.T, all []pack.Pack, known pack.Known, c combination) {
	t.Helper()
	stack, err := setup.New(setup.Wanted{Folder: "/srv/media", User: "1000:1000", Timezone: "Europe/London", Apps: c.Apps}, all)
	if err != nil {
		t.Fatal(err)
	}
	const madeUp = "made-up-secret"
	typed := map[string]string{"login.name": "sam", "login.password": madeUp}
	if c.From != "torrents" {
		for name, value := range map[string]string{
			"usenet-provider@other.address": "news.example.com", "usenet-provider@other.name": "sam", "usenet-provider@other.password": madeUp, "usenet-provider@other.connections": "10",
			"usenet-provider@other-2.address": "block.example.com", "usenet-provider@other-2.name": "sam", "usenet-provider@other-2.password": madeUp, "usenet-provider@other-2.connections": "5",
			"usenet-indexer@other.address": "https://indexer.example.com", "usenet-indexer@other.key": madeUp,
		} {
			typed[name] = value
		}
	}
	for _, id := range c.Sites {
		typed["scraper@"+id+".key"] = madeUp
	}
	for _, p := range stack.Apps {
		if p.Run.Takes != nil {
			typed[p.ID] = "[Interface]\nPrivateKey = a\nAddress = 10.0.0.2/32\n[Peer]\nPublicKey = b\nEndpoint = 203.0.113.7:51820\n"
		}
		for _, q := range setup.Asks(p) {
			for _, f := range q.Fields {
				name := string(q.Ask) + "." + f.ID
				if typed[name] = madeUp; len(f.Options) > 0 {
					typed[name] = f.Options[0].ID
				}
			}
		}
	}
	if !slices.ContainsFunc(stack.Apps, func(p pack.Pack) bool {
		return slices.ContainsFunc(p.Run.Accounts, func(a pack.Account) bool { return a.Ask == pack.Login })
	}) {
		delete(typed, "login.name")
		delete(typed, "login.password")
	}
	if err := stack.Take(typed, known); err != nil {
		t.Fatal(err)
	}
	work, err := stack.Work(nil, setup.Now{
		Used: func(string) bool { return false }, Read: func(string) ([]byte, error) { return nil, nil }, Has: func(string) bool { return false },
		SignIns: engine.SignIns{Folder: signin.Folder(t.TempDir()), Typed: typed},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := desk.Review(stack); err != nil {
		t.Fatal(err)
	}
	asked, sites := false, 0
	for _, step := range work.Steps {
		if step.File != nil && step.File.Asks() {
			_, missing := step.File.Fill(typed)
			if missing {
				t.Errorf("something is missing in %s", step.File.Path)
			}
			asked = asked || strings.Contains(step.File.Text, "news.example.com")
		}
		if step.Entry != nil {
			body := string(step.Entry.Body)
			asked = asked || strings.Contains(body, "news.example.com")
			if strings.Contains(body, "{typed scraper@") {
				sites++
			}
		}
		if strings.Contains(step.Say()+step.Command(), madeUp) {
			t.Errorf("the plan has a secret in it: %s", step.Say())
		}
	}
	if asked != (c.From != "torrents") {
		t.Errorf("an app gets the usenet provider: %t", asked)
	}
	if sites != len(c.Sites) {
		t.Errorf("Prowlarr gets %d scrapers, want %q", sites, c.Sites)
	}
	for _, p := range stack.Apps {
		for _, say := range work.Finish {
			if strings.Contains(say, p.Name+" can't open") && strings.Contains(say, "gets nothing new") {
				t.Errorf("%s can't work like this: %s", p.Name, say)
			}
		}
	}
}
