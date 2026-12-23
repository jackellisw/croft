package setup_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// unheld are packs whose Keeper can't keep new downloads away from a client.
func unheld(t *testing.T) []pack.Pack {
	t.Helper()
	known := linked(t)
	for i := range known {
		if known[i].ID == "keeper" {
			known[i].Links[0].Hold, known[i].Links[0].NoHold = nil, true
		}
	}
	return known
}

func about(work []engine.Step, client string) []engine.Action {
	var found []engine.Action
	for _, step := range work {
		if step.Entry != nil && step.Container == "croft-keeper" && step.Entry.What == client {
			found = append(found, step.Do)
		}
	}
	return found
}

// Such an app doesn't get a client that shall have nothing new. One that it has
// already stays, with a word about it.
func TestClientThatCantWait(t *testing.T) {
	const paused = "no_new_downloads: [loader]\n"
	known := unheld(t)
	first := plan(t, known, "", wanted("keeper, sharer, loader", paused))
	if got := about(first.Steps, "Loader"); len(got) != 0 {
		t.Errorf("a new Keeper gets Loader: %v", got)
	}
	if got := about(first.Steps, "Sharer"); !slices.Equal(got, []engine.Action{engine.Add}) {
		t.Errorf("Keeper doesn't get Sharer: %v", got)
	}
	const say = "Croft can't stop Keeper from sending new downloads to Loader."
	if strings.Contains(first.Say, say) {
		t.Error("Croft warns about a client that Keeper never had")
	}

	later := plan(t, known, wanted("keeper, sharer, loader", ""), wanted("keeper, sharer, loader", paused))
	if got := about(later.Steps, "Loader"); len(got) != 0 {
		t.Errorf("Croft does %v to the Loader in Keeper", got)
	}
	if !strings.Contains(later.Say, say) {
		t.Errorf("Croft doesn't say that Loader goes on: %q", later.Say)
	}

	back := plan(t, known, wanted("keeper, sharer, loader", paused), wanted("keeper, sharer, loader", ""))
	if got := about(back.Steps, "Loader"); !slices.Equal(got, []engine.Action{engine.Add}) {
		t.Errorf("Loader is back, and Keeper gets %v", got)
	}
}

// What another app has to have first comes before the connection, and what uses
// the connections comes at the end.
func TestPlacesOfAFirst(t *testing.T) {
	known := linked(t)
	for i := range known {
		same := []pack.Test{{At: "name", Is: "{peer.id}"}}
		switch known[i].ID {
		case "loader":
			known[i].Calls["shelves"] = pack.Call{Get: "/shelves"}
			known[i].Calls["add-shelf"] = pack.Call{Post: "/shelves", Body: map[string]any{"name": "{peer.id}"}}
			known[i].First = []pack.First{{Call: "add-shelf", What: "a shelf for Keeper", List: "shelves", Each: ".", Same: same, With: "keeping", When: pack.Early}}
		case "keeper":
			known[i].Offers = []string{"keeping"}
			known[i].Calls["fetch"] = pack.Call{Post: "/clients/{id}/fetch"}
			known[i].First = append(
				known[i].First,
				pack.First{Call: "fetch", What: "the news", List: "clients", Each: ".", Of: same, Same: same, With: "loading", When: pack.Last},
				pack.First{Call: "add-tag", What: "a tag", List: "tags", Each: ".", Same: same, With: "loading"},
			)
		}
	}
	var order []string
	for _, step := range plan(t, known, "", wanted("keeper, loader", "")).Steps {
		if step.Do == engine.Add {
			order = append(order, step.Entry.What)
		}
	}
	if want := []string{"its library folder", "a shelf for Keeper", "Loader", "a tag", "the news"}; !slices.Equal(order, want) {
		t.Errorf("the order is %q, want %q", order, want)
	}
}
