package packs_test

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

// usenet is a new stack that both saves and streams, with what somebody typed.
func usenet(t *testing.T, typed map[string]string) ([]engine.Entry, setup.Work) {
	t.Helper()
	all, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	known, err := pack.LoadKnown(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	s, err := setup.Read([]byte(`
format: 1
folder: /srv/media
user: "1000:1000"
timezone: Europe/London
apps: [seerr, sonarr, radarr, prowlarr, sabnzbd, infinidysk-v2, jellyfin]
`), all)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Take(typed, known); err != nil {
		t.Fatal(err)
	}
	work, err := s.Work(nil, setup.Now{Used: func(string) bool { return false }})
	if err != nil {
		t.Fatal(err)
	}
	var entries []engine.Entry
	for _, step := range work.Steps {
		if step.Entry != nil && step.Entry.Asked && strings.Contains(step.Entry.What, "usenet") {
			entries = append(entries, *step.Entry)
		}
	}
	return entries, work
}

func body(t *testing.T, e engine.Entry) map[string]any {
	t.Helper()
	var b map[string]any
	if err := json.Unmarshal(e.Body, &b); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSeveralUsenetAccounts(t *testing.T) {
	typed := map[string]string{
		"usenet-provider@frugal.name": "sam", "usenet-provider@frugal.password": "secret-one", "usenet-provider@frugal.connections": "11",
		"usenet-provider@eweka.name": "sam", "usenet-provider@eweka.password": "secret-two", "usenet-provider@eweka.connections": "8", "usenet-provider@eweka.role": "main",
		"usenet-indexer@nzbgeek.key": "secret-three", "usenet-indexer@other.address": "https://indexer.example.test/", "usenet-indexer@other.key": "secret-four",
	}
	entries, work := usenet(t, typed)
	type server struct {
		connections, priority any
	}
	servers, indexers := map[string]server{}, map[string]string{}
	for _, e := range entries {
		b := body(t, e)
		if e.App == "SABnzbd" {
			servers["SABnzbd "+b["host"].(string)] = server{b["connections"], b["priority"]}
			if b["port"] != 563.0 || b["ssl"] != true || !e.Form || !e.Removable() {
				t.Errorf("SABnzbd gets %s", e.Body)
			}
		}
		if e.App == "InfiniDysk 2.x" {
			list := b["changes"].(map[string]any)["providers"].([]any)
			last := list[len(list)-1].(map[string]any)
			servers["InfiniDysk "+last["hostname"].(string)] = server{last["max_connections"], last["priority"]}
			if list[0] != "{others}" || last["port"] != 563.0 || last["tls"] != true || !e.Removable() {
				t.Errorf("InfiniDysk gets %s", e.Body)
			}
		}
		if e.App == "Prowlarr" {
			for _, f := range b["fields"].([]any) {
				if f := f.(map[string]any); f["name"] == "baseUrl" {
					indexers[b["name"].(string)] = f["value"].(string)
				}
			}
		}
	}
	// The two apps share what each provider allows, and never go over it.
	if want := map[string]server{
		"SABnzbd news.eweka.nl": {4.0, 0.0}, "InfiniDysk news.eweka.nl": {4.0, 0.0},
		"SABnzbd news.frugalusenet.com": {6.0, 1.0}, "InfiniDysk news.frugalusenet.com": {5.0, 1.0},
	}; !maps.Equal(servers, want) {
		t.Errorf("the providers are %v", servers)
	}
	if want := map[string]string{"api.nzbgeek.info": "https://api.nzbgeek.info", "indexer.example.test": "https://indexer.example.test"}; !maps.Equal(indexers, want) {
		t.Errorf("the indexers are %v", indexers)
	}
	if plan, err := json.Marshal(work); err != nil || strings.Contains(string(plan), "secret-") {
		t.Errorf("the plan has a password in it, %v", err)
	}
}

// Everybody who picks a service sends a password to its address.
func TestKnownServices(t *testing.T) {
	known, err := pack.LoadKnown(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	if len(known[pack.ScraperSite]) == 0 { // TestScraperWithAKey goes through them.
		t.Error("Croft knows no scraper")
	}
	for ask, field := range map[pack.Ask]string{pack.UsenetProvider: "password", pack.UsenetIndexer: "key"} {
		if len(known[ask]) < 2 {
			t.Errorf("Croft knows only %d services for %s", len(known[ask]), ask)
		}
		for _, s := range known[ask] {
			name := string(ask) + "@" + s.ID
			typed := map[string]string{name + "." + field: "secret"}
			if ask == pack.UsenetProvider {
				typed[name+".name"], typed[name+".connections"] = "sam", "10"
			}
			entries, _ := usenet(t, typed)
			address := s.Values["address"]
			if len(entries) == 0 || !slices.ContainsFunc(entries, func(e engine.Entry) bool { return strings.Contains(string(e.Body), `"`+address+`"`) }) {
				t.Errorf("no app gets %s", address)
			}
			// Croft keeps the site that the person sees and the address together.
			if ask == pack.UsenetProvider && !strings.HasSuffix(address, "."+s.Site) {
				t.Errorf("%s has the address %s", s.Site, address)
			}
		}
	}
}
