package pack_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jackellisw/croft/internal/pack"
)

const services = `usenet-provider:
  - {id: quick, name: Quick, site: quick.example.test, values: {address: news.quick.example.test}, source: "https://quick.example.test/help"}
usenet-indexer:
  - {id: open, name: Open, site: open.example.test, values: {address: "https://api.open.example.test", key: ""}, source: "https://open.example.test/api"}
`

func TestLoadKnown(t *testing.T) {
	load := func(text string) (pack.Known, error) {
		return pack.LoadKnown(fstest.MapFS{"usenet.yaml": {Data: []byte(text)}})
	}
	known, err := load(services)
	if err != nil || known[pack.UsenetProvider][0].Values["address"] != "news.quick.example.test" || known[pack.UsenetIndexer][0].Name != "Open" {
		t.Fatalf("got %+v, %v", known, err)
	}
	// A password goes to these addresses, so half an entry must not get in.
	for name, tt := range map[string][3]string{
		"no encryption for a provider":  {"address: news.quick.example.test", "address: \"news.quick.example.test:119\"", "must be only a name"},
		"no encryption for an indexer":  {"https://api.open", "http://api.open", "must start with https://"},
		"a login in the address":        {"https://api.open", "https://sam:x@api.open", "hold no key"},
		"no address":                    {"address: news.quick.example.test", "address: \"\"", "must be only a name"},
		"no source":                     {", source: \"https://quick.example.test/help\"", "", "it needs a source"},
		"no site":                       {"site: quick.example.test, ", "", "it needs a name, and a site"},
		"a key":                         {`key: ""`, `key: abc`, "doesn't belong in this file"},
		"the ID that means another one": {"id: quick", "id: other-2", "not start with other"},
		"an ID that can't be in a name": {"id: quick", "id: Quick.1", "only small letters"},
		"another account":               {"usenet-indexer:", "login:", "no known services"},
		"a field that nobody reads":     {"name: Quick", "name: Quick, price: 3", "price"},
	} {
		if !strings.Contains(services, tt[0]) {
			t.Fatalf("%s: the test changes nothing", name)
		}
		if _, err := load(strings.Replace(services, tt[0], tt[1], 1)); err == nil || !strings.Contains(err.Error(), tt[2]) {
			t.Errorf("%s: want %q, got %v", name, tt[2], err)
		}
	}
	twice := strings.Replace(services, "usenet-indexer:", "  - {id: quick, name: Q, site: q.example.test, values: {address: news.q.example.test}, source: \"https://q.example.test\"}\nusenet-indexer:", 1)
	if _, err := load(twice); err == nil || !strings.Contains(err.Error(), "is there twice") {
		t.Errorf("the same ID twice: %v", err)
	}
}

const scraper = `scraper:
  - id: quick
    name: Quick
    site: quick.example.test
    short: Its own search
    only_films: true
    values: {address: "https://quick.example.test/api"}
    feeds: {one: a/cached, two: b/cached}
    key: {name: Your Quick key, why: From Quick, say: Quick shows it., same: quick-key}
    source: https://quick.example.test/help
`

func TestLoadKnownScrapers(t *testing.T) {
	load := func(files map[string]string) (pack.Known, error) {
		fsys := fstest.MapFS{}
		for name, text := range files {
			fsys[name] = &fstest.MapFile{Data: []byte(text)}
		}
		return pack.LoadKnown(fsys)
	}
	known, err := load(map[string]string{"usenet.yaml": services, "scrapers.yaml": scraper})
	if err != nil || len(known[pack.UsenetIndexer]) != 1 || len(known[pack.ScraperSite]) != 1 {
		t.Fatalf("got %+v, %v", known, err)
	}
	s := known[pack.ScraperSite][0]
	for debrid, want := range map[string]string{"one": "https://quick.example.test/api/a/cached", "two": "https://quick.example.test/api/b/cached", "three": "", "": ""} {
		if got := s.For(debrid); got != want {
			t.Errorf("for %q the address is %q, want %q", debrid, got, want)
		}
	}
	if s.Key.Same != "quick-key" || !s.OnlyFilms {
		t.Errorf("got %+v", s)
	}
	for name, tt := range map[string][3]string{
		"no encryption":            {`"https://quick.example.test/api"`, `"http://quick.example.test/api"`, "must start with https://"},
		"no few words":             {"    short: Its own search\n", "", "a scraper needs short and feeds"},
		"no feeds":                 {"    feeds: {one: a/cached, two: b/cached}\n", "", "a scraper needs short and feeds"},
		"a feed that leaves":       {"a/cached", "../other", "must be the end of an address"},
		"a feed with a query":      {"a/cached", "\"a?key=1\"", "must be the end of an address"},
		"no words about its key":   {"why: From Quick, ", "", "a scraper needs key"},
		"a question with no name":  {"same: quick-key", "same: Quick.1", "a scraper needs key"},
		"feeds for something else": {"scraper:", "usenet-indexer:", "only for a scraper"},
	} {
		if !strings.Contains(scraper, tt[0]) {
			t.Fatalf("%s: the test changes nothing", name)
		}
		if _, err := load(map[string]string{"scrapers.yaml": strings.Replace(scraper, tt[0], tt[1], 1)}); err == nil || !strings.Contains(err.Error(), tt[2]) {
			t.Errorf("%s: want %q, got %v", name, tt[2], err)
		}
	}
	if _, err := load(nil); err == nil {
		t.Error("there are no services, and nobody hears of it")
	}
}
