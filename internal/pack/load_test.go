package pack_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jackellisw/croft/internal/pack"
)

const good = `format: 1
id: example
name: Example
what: Watch films and TV
job: media-server
recognise: {images: ["*/example"]}
run:
  image: example.org/example
  version: "1"
  digest: sha256:0000000000000000000000000000000000000000000000000000000000000000
  ports: {web: 80}
  folders: {config: /config}
  accounts:
    - {ask: login, call: add-login, list: items, each: ., same: [{at: name, is: "{login.name}"}], undo: remove, ours: [{at: made, is: croft}]}
needs:
  - {folder: library, access: read, where: {call: items, each: ., paths: path}}
  - {job: vpn, network: true, optional: true, why: It hides your address.}
api:
  port: web
  header: X-Key
  value: "{key}"
  key:
    - {file: /config/app.json, format: json, at: key}
calls:
  status: {get: /status, effect: none}
  items: {get: /items, effect: none}
  file: {get: "/file/{id}", effect: none, reads_media: true}
  recheck: {post: /recheck, effect: refresh, why: Looks again., done: {call: progress, must: {at: state, is: over}}}
  progress: {get: "/recheck/{id}", effect: none}
  add: {post: /links, effect: change, why: Adds a link.}
  add-login: {post: /logins, form: true, body: {name: "{login.name}"}, effect: change, why: Adds a login.}
  remove: {delete: "/links/{id}", effect: change, why: Removes a link.}
checks:
  - id: answers
    call: status
    must: {at: ready, is: true}
    ok: It answers.
    broken: It isn't answering.
  - id: items
    after: [answers]
    call: items
    refresh: recheck
    each: .
    must: {at: state, not_in: [bad]}
    empty: {status: skipped, say: Nothing here.}
    note: {only: [{at: old, is: true}], say: "{name} is old.", minor: true}
    short: {ok: Items are fine, note: An item is old}
    ok: Items are fine.
    broken: An item is bad.
  - id: tunnel
    after: [answers, through-vpn]
    call: status
    must: {at: tunnel, is: up}
    healthy: true
    down: true
    ok: The tunnel is up.
    broken: The tunnel is down.
connect:
  other: {call: add, undo: remove}
backup: {include: [/config]}
follow:
  - kind: film
    call: items
    each: .
    ids: {tmdb: {at: id}}
    titles: [title]
    year: year
    file: path
    queue: {call: status, each: queue, item: item, item_id: id, size: size, left: left}
    has: "It has {item}."
    lacks: {say: "It doesn't have {item}.", after: [items]}
    stops:
      - {queued: true, only: [{at: late, is: true}], state: waiting, short: "Late, {progress}", say: "{item} is late.", after: [answers]}
      - {short: Not here yet, say: "{item} isn't here yet."}
  - kind: tv
    call: items
    each: .
    ids: {tvdb: {at: id}}
    titles: [title]
    year: year
    parts:
      one: episode
      many: episodes
      wanted: aired
      here: files
      list: {call: status, each: ., id: id, name: "{title}", got: {at: here, is: true}}
    has: "It has {item}."
    lacks: {say: "It doesn't have {item}."}
playing:
  call: items
  each: .
  device: [device]
  title: ["{name}"]
  converted: [{at: way, is: changed}]
  direct: [{at: way, is: same}]
  why: [{at: reason, words: {sound: It can't play the sound}}]
next:
  id: film.id
  series: film.series
  at: at
  length: film.length
  second: 1000
  each: list
  item: {id: id, file: path, title: ["{name}"], series: series, season: season, episode: number}
  one: items
  after: items
  new: items
  of: items
  read: file
speed:
  - id: ahead
    name: read ahead
    call: items
    each: .
    which: id
    title: name
    at: ahead
    save: add
    values: {fastest: 3, balanced: 2, light: null}
  - id: cache
    name: cache
    option: --cache
    values: {fastest: big, balanced: big, light: small}
    by_hand: Set it in your Compose file
  - {id: mode, name: mode, call: status, at: mode, save: add, usual: a, values: {fastest: b, balanced: a, light: a}}
connections: {call: items, each: ., which: id, title: name, host: host, at: most, save: add}
`

// keepsFilms belongs to an app that streams.
const keepsFilms = `
keeps:
  - set:
      - {in: [{flag: cache}, {env: CACHE}, {file: /config/app.json, format: json, at: args, flag: cache}], usual: "off", is: full}
    call: status
    only: [{at: cache, is: true}]
    for: {at: hours, unit: h, usual: 1h}
    fleeting: true
`

func TestParseAcceptsAGoodPack(t *testing.T) {
	p, err := pack.Parse([]byte(good))
	if err != nil {
		t.Fatal(err)
	}
	if p.ID != "example" || len(p.Checks) != 3 || p.Calls["recheck"].Effect != pack.Refresh {
		t.Errorf("Parse lost data: %+v", p)
	}
}

func TestParseAcceptsAPackThatOnlyChecks(t *testing.T) {
	image := "  image: example.org/example\n  version: \"1\"\n  digest: sha256:" + strings.Repeat("0", 64) + "\n"
	p, err := pack.Parse([]byte(strings.Replace(good, image, "", 1)))
	if err != nil || p.Starts() {
		t.Errorf("got %v, and Starts is %v", err, p.Starts())
	}
}

// One answer can also be neither good nor bad.
func TestParseAcceptsAFilterForOneAnswer(t *testing.T) {
	_, err := pack.Parse([]byte(strings.Replace(good, "    must: {at: ready, is: true}\n", "    must: {at: ready, is: true}\n    only: [{at: size, not_in: [0]}]\n    empty: {status: unknown, say: It has nothing yet.}\n", 1)))
	if err != nil {
		t.Error(err)
	}
}

// An app that only reads a folder still needs it to be there.
func TestParseAcceptsAFolderToMake(t *testing.T) {
	p, err := pack.Parse([]byte(strings.Replace(good, "  ports: {web: 80}\n", "  ports: {web: 80}\n  makes: [library/films]\n", 1)))
	if err != nil || len(p.Run.Makes) != 1 {
		t.Errorf("got %v, and %q", err, p.Run.Makes)
	}
}

// An app can do a job with one of several others, each in a setting of its own.
func TestParseAcceptsTwoLinksForAJob(t *testing.T) {
	p, err := pack.Parse([]byte(strings.Replace(good, "connect:\n", "links: [{job: scraper, call: items, each: ., name: name, url: url}, {job: scraper, as: other-scraper, call: items, each: ., name: name, url: other}]\nconnect:\n", 1)))
	if err != nil {
		t.Fatal(err)
	}
	if first, second := p.Links[0].ReachID(), p.Links[1].ReachID(); first != "reaches-scraper" || second != "reaches-other-scraper" {
		t.Errorf("got %s and %s", first, second)
	}
}

func TestParseFillsInTheKind(t *testing.T) {
	tv := good[strings.Index(good, "  - kind: tv"):]
	one := strings.Replace(strings.Replace(good, tv, "", 1), "  - kind: film\n    call", "  - call", 1)
	p, err := pack.Parse([]byte(strings.Replace(one, "job: media-server", "job: film-manager", 1)))
	if err != nil {
		t.Fatal(err)
	}
	if p.Follows(pack.Film) == nil || p.Follows(pack.TV) != nil || p.Follow[0].Stops[1].State != pack.Stuck {
		t.Errorf("got %+v", p.Follow)
	}
}

const signIn = "  sign_in: {name: Your sign-in, say: Ask for access., user: Name, token: Token, note: It opens everything., ended: your access has ended}\n"

// Nobody can look up the digest of a private image without a sign-in.
func TestParseAcceptsAPrivateImage(t *testing.T) {
	digest := "  digest: sha256:" + strings.Repeat("0", 64) + "\n"
	p, err := pack.Parse([]byte(strings.Replace(good, digest, signIn, 1)))
	if err != nil || !p.Starts() || p.Run.SignIn.Ended == "" {
		t.Errorf("got %+v, %v", p.Run, err)
	}
}

const loads = `format: 1
id: both
name: Both
job: download-client
source: debrid
recognise: {images: ["*/both"]}
run:
  image: example.org/both
  version: "1"
  digest: sha256:0000000000000000000000000000000000000000000000000000000000000000
  folders: {config: /config}
  files: [{path: /config/app.yml, text: "accounts:\n"}]
  also: {source: usenet-streamed, name: Both for usenet, offers: [loading], text: "more: {backups}\n", backup: "{name: a}"}
provides: [streams]
offers: [sharing]
`

// A download client can take usenet too, in the one file with its settings.
func TestParseAlso(t *testing.T) {
	if p, err := pack.Parse([]byte(loads)); err != nil || p.Run.Also.Name != "Both for usenet" {
		t.Fatalf("got %+v, %v", p.Run, err)
	}
	for _, tt := range []struct{ name, old, new, want string }{
		{"another source", "source: usenet-streamed", "source: torrents", "source must be usenet"},
		{"the app's own name", "name: Both for usenet", "name: Both", "a name of its own"},
		{"no way to reach it", "offers: [loading], ", "", "and offers"},
		{"no place for the backups", "{backups}", "none", "{backups}"},
		{"no settings", "  files: [{path: /config/app.yml, text: \"accounts:\\n\"}]\n", "", "one file in run.files"},
	} {
		text := strings.Replace(loads, tt.old, tt.new, 1)
		if _, err := pack.Parse([]byte(text)); text == loads || err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: got %v, want %q", tt.name, err, tt.want)
		}
	}
}

func TestParseRejects(t *testing.T) {
	tests := []struct {
		name, old, new, want string
	}{
		{"an unknown field", "name: Example", "name: Example\ncolour: red", "colour"},
		{"a tag instead of a digest", "sha256:" + strings.Repeat("0", 64), "latest", "run.digest"},
		{"a call with no effect", "{get: /status, effect: none}", "{get: /status}", "calls.status: effect"},
		{"a change with no reason", ", why: Adds a link.", "", "calls.add: effect change needs a why"},
		{"a delete that claims no effect", `{delete: "/links/{id}", effect: change, why: Removes a link.}`, `{delete: "/links/{id}", effect: none}`, "calls.remove: delete"},
		{"a check that changes the app", "    call: items\n", "    call: add\n", `"add" must have effect none`},
		{"a refresh that nobody can see the end of", ", done: {call: progress, must: {at: state, is: over}}", "", "calls.recheck: done"},
		{"a refresh that changes the app", "refresh: recheck", "refresh: add", `"add" must have effect refresh`},
		{"a check that uses an unlisted call", "    call: items\n", "    call: secret\n", `no call named "secret"`},
		{"a check that reads media without asking", "    call: items\n", "    call: file\n", "reads media"},
		{"a list check that ignores an empty list", "    empty: {status: skipped, say: Nothing here.}\n", "", "each and empty"},
		{"a filter that ignores what it leaves out", "    must: {at: ready, is: true}\n", "    must: {at: ready, is: true}\n    only: [{at: size, not_in: [0]}]\n", "only and empty"},
		{"a check of one answer that is happy with one", "    must: {at: ready, is: true}\n", "    must: {at: ready, is: true}\n    enough: one\n", "enough needs each"},
		{"variables and a call", "    call: status\n    must: {at: tunnel, is: up}\n    healthy: true\n    down: true\n", "    call: status\n    variables: [TUNNEL]\n    must: {at: value, is: up}\n    empty: {status: broken, say: It has none.}\n", "variables take the place of call"},
		{"a variable that isn't one", "    call: status\n    must: {at: tunnel, is: up}\n    healthy: true\n    down: true\n", "    variables: [not a name]\n    must: {at: value, is: up}\n    empty: {status: broken, say: It has none.}\n", `can't read "not a name"`},
		{"variables with nothing to say when none is set", "    call: status\n    must: {at: tunnel, is: up}\n    healthy: true\n    down: true\n", "    variables: [TUNNEL]\n    must: {at: value, is: up}\n", "only and empty"},
		{"a sentence that shows a variable", "    call: status\n    must: {at: tunnel, is: up}\n    healthy: true\n    down: true\n    ok: The tunnel is up.", "    variables: [TUNNEL]\n    must: {at: value, is: up}\n    empty: {status: broken, say: It has none.}\n    ok: \"The tunnel is {value}.\"", "can't show"},
		{"evidence that shows a variable", "    call: status\n    must: {at: tunnel, is: up}\n    healthy: true\n", "    variables: [TUNNEL]\n    must: {at: value, is: up}\n    empty: {status: broken, say: It has none.}\n", "variables take the place of call"},
		{"a check that waits for a later one", "  - id: answers\n", "  - id: answers\n    after: [items]\n", "earlier check"},
		{"a job Croft doesn't know", "job: media-server", "job: teapot", "job"},
		{"a download client with no source", "job: media-server", "job: download-client", "has a source"},
		{"a playback test that can't tell where a file is", "    must: {at: state, not_in: [bad]}\n", "    read: file\n", "read and file go together"},
		{"a test with two conditions", "{at: ready, is: true}", "{at: ready, is: true, exists: true}", "set one of is"},
		{"a link that can't be undone", "{call: add, undo: remove}", "{call: add}", "connect.other.undo"},
		{"no way to stop new downloads", "connect:\n", "links: [{job: download-client, call: items, each: ., name: name, url: url}]\nconnect:\n", "needs hold and save"},
		{"a connection that belongs to no link", "{call: add, undo: remove}", "{call: add, undo: remove, link: others}", `no link has the name "others"`},
		{"a call before it that only looks", "{call: add, undo: remove}", "{call: add, undo: remove, before: [status]}", `"status" must have effect change`},
		{"a call before it that takes something away", "{call: add, undo: remove}", "{call: add, undo: remove, before: [remove]}", "must be a post call"},
		{"a choice that nobody can test", "{call: add, undo: remove}", "{call: add, undo: remove, chosen: [{at: url}]}", "set one of is"},
		{"a whole file with a place in it", "format: json, at: key}", "format: text, at: key}", "the whole file is the key"},
		{"a key outside the app's folders", "/config/app.json", "/etc/shadow", "not inside run.folders"},
		{"a place inside a value of a file", "format: json, at: key}", "format: json, at: key, inside: key}", "inside is only for sqlite"},
		{"a key path that climbs out", "/config/app.json", "/config/../etc/shadow", "not inside run.folders"},
		{"a header with no value", "  value: \"{key}\"\n", "", "header and value go together"},
		{"a login with no key", "  key:\n    - {file: /config/app.json, format: json, at: key}\n", "", "say where to read the key"},
		{"a check that reads a file and tests a value", "    must: {at: state, not_in: [bad]}\n", "    must: {at: state, not_in: [bad]}\n    read: file\n    file: path\n", "Only must and paths"},
		{"calls with no way to reach the app", good[strings.Index(good, "api:"):strings.Index(good, "calls:")], "", "calls need an api"},
		{"a pack with nothing to check", good[strings.Index(good, "checks:"):strings.Index(good, "connect:")], "", "a pack needs checks"},
		{"a folder with no access", "{folder: library, access: read,", "{folder: library,", "access must be"},
		{"a need for a job Croft doesn't know", "{job: vpn, network: true", "{job: teapot, network: true", "job \"teapot\""},
		{"a network from an app that isn't a VPN", "{job: vpn, network: true", "{job: indexer-manager, network: true", "network is only for a vpn"},
		{"a check that waits for a VPN nothing needs", "  - {job: vpn, network: true, optional: true, why: It hides your address.}\n", "", "earlier check"},
		{"a VPN that needs another", "job: media-server", "job: vpn", "a vpn can't need another"},
		{"a folder found with a call that isn't listed", "where: {call: items,", "where: {call: secret,", `no call named "secret"`},
		{"a folder found with no path", "where: {call: items, each: ., paths: path}", "where: {call: items, each: .}", "where needs paths"},
		{"a health test on its own", "    must: {at: tunnel, is: up}\n    healthy", "    paths: path\n    healthy", "healthy needs must"},
		{"a film list that changes the app", "kind: film\n    call: items", "kind: film\n    call: add", `"add" must have effect none`},
		{"a film list that reads media", "kind: film\n    call: items", "kind: film\n    call: file", "reads media"},
		{"a queue that changes the app", "queue: {call: status", "queue: {call: recheck", `"recheck" must have effect none`},
		{"a queue that looks in no list", "queue: {call: status, each: queue, ", "queue: {call: status, ", "queue.each must be"},
		{"a queue for one item at a time", "queue: {call: status", "queue: {call: progress", "it has no placeholders"},
		{"a queue that doesn't say what its entries are for", "item: item, item_id: id, ", "", "item and item_id are required"},
		{"a size without what is left", "size: size, left: left", "size: size", "size and left go together"},
		{"a stop about a queue that isn't there", "    queue: {call: status, each: queue, item: item, item_id: id, size: size, left: left}\n", "", "queued needs a queue"},
		{"a stop with a state that Croft doesn't know", "state: waiting", "state: asleep", "state must be one of"},
		{"a stop without a short sentence", "short: Not here yet, ", "", "say and short are required"},
		{"a stop with a short sentence that isn't", "short: Not here yet, ", "short: It is not here as far as anybody can tell now, ", "at most 8 words"},
		{"a kind that Croft doesn't know", "kind: tv", "kind: radio", "kind must be one of"},
		{"a kind that is there twice", "kind: tv", "kind: film", "each only once"},
		{"a kind that the job already says", "job: media-server", "job: film-manager", "the kind follows from the job"},
		{"a job that nothing goes through", "job: media-server", "job: indexer-manager", "nothing goes through an app with the job"},
		{"a list that needs a title", "items: {get: /items, effect: none}", "items: {get: /items, query: {q: \"{title}\"}, effect: none}", "also needs all"},
		{"parts without a word for them", "      one: episode\n", "", "one and many are the words"},
		{"parts that nobody counts", "      wanted: aired\n", "", "wanted and here are required"},
		{"a list of parts that reads media", "list: {call: status", "list: {call: file", "reads media"},
		{"a list of parts without names", "name: \"{title}\", ", "", "id, name and got are required"},
		{"a film list found with a filter", "    each: .\n    ids: {tmdb", "    each: a[b=c]\n    ids: {tmdb", "follow[0].each must be"},
		{"what plays, from a call that changes the app", "playing:\n  call: items", "playing:\n  call: add", `"add" must have effect none`},
		{"what plays, from a call that reads media", "playing:\n  call: items", "playing:\n  call: file", "reads media"},
		{"what plays, without a way to tell it is direct", "  direct: [{at: way, is: same}]\n", "", "how to tell direct from converted"},
		{"a long reason", "It can't play the sound", "It can't play the sound that this film has in it", "at most 8 words"},
		{"an empty answer with no test", "items: {get: /items, effect: none}", "items: {get: /items, effect: none, none: {at: size}}", "calls.items.none: set one of is"},
		{"a list of films that doesn't say whether the file is there", "    file: path\n", "    added: since\n", "also has its titles and its file"},
		{"a media server that says what somebody wants", "    each: .\n    ids: {tmdb", "    each: .\n    only: [{at: wanted, is: true}]\n    ids: {tmdb", "only is for an app that finds items"},
		{"a test with two questions", "only: [{at: late, is: true}]", "only: [{at: late, is: true, future: true}]", "set one of is, in, not_in, exists and future"},
		{"a film with no year", "    year: year\n", "", "ids, titles and year are required"},
		{"a stop explained by a check that isn't there", "after: [answers]}\n      - {short", "after: [weather]}\n      - {short", `"weather" must name a check or a link`},
		{"a variable that Croft sets itself", "  ports: {web: 80}\n", "  ports: {web: 80}\n  env: {TZ: Etc/UTC}\n", `run.env: Croft can't set "TZ"`},
		{"a variable that Docker Compose would change", "  ports: {web: 80}\n", "  ports: {web: 80}\n  env: {PLACE: $HOME}\n", "run.env.PLACE"},
		{"a way to see that it is ready, without words", "  ports: {web: 80}\n", "  ports: {web: 80}\n  ready: {call: status, must: {at: total, not_in: [0]}}\n", "run.ready needs must and until"},
		{"a way to see that it is ready that reads media", "  ports: {web: 80}\n", "  ports: {web: 80}\n  ready: {call: file, must: {at: total, not_in: [0]}, until: load}\n", "a call that reads no media"},
		{"an entry to switch on that nothing can save", "other: {call: add, undo: remove}", "other: {call: add, undo: remove, on: {call: remove, at: enable}}", "a put call with one placeholder"},
		{"a folder to make that the app has no part in", "  ports: {web: 80}\n", "  ports: {web: 80}\n  makes: [downloads/new]\n", "must be inside a shared folder that the app needs"},
		{"a folder for an app that never uses one", "  ports: {web: 80}\n", "  ports: {web: 80}\n  makes: [downloads/films]\n", "inside a shared folder that the app needs"},
		{"a folder outside the shared one", "  ports: {web: 80}\n", "  ports: {web: 80}\n  makes: [library/../films]\n", "inside a shared folder that the app needs"},
		{"a part of a folder with no place for it", "{folder: library, access: read,", "{folder: library, part: books, access: read,", "part and at go together"},
		{"a part outside its folder", "{folder: library, access: read,", "{folder: library, part: ../books, at: /books, access: read,", "part must be a folder inside"},
		{"a part at no full path", "{folder: library, access: read,", "{folder: library, part: books, at: books, access: read,", "at must be a full path"},
		{"a part of a mount", "{folder: library, access: read,", "{folder: streams, part: books, at: /books, access: read,", "a mount can't be in parts"},
		{"a redirect with a key", "status: {get: /status, effect: none}", "status: {get: /status, effect: none, redirect: true}", "redirect needs an open get call"},
		{"a status that is no fault", "status: {get: /status, effect: none}", "status: {get: /status, effect: none, faults: [200]}", "faults must be HTTP statuses from 500 to 599"},
		{"another place for a folder that the app doesn't have", `{images: ["*/example"]}`, `{images: ["*/example"], moved: {images: [me/example], folders: {data: /data}}}`, "recognise.moved.folders.data"},
		{"another place without an image", `{images: ["*/example"]}`, `{images: ["*/example"], moved: {folders: {config: /data}}}`, "recognise.moved needs images and folders"},
		{"a permission with no reason", "  ports: {web: 80}\n", "  ports: {web: 80}\n  permissions: {security: [\"apparmor:unconfined\"]}\n", "run.permissions"},
		{"a key for apps that have nothing to use", "  key:\n", "  key_for_apps: [{env: OTHER_KEY}]\n  key:\n", "api.key_for_apps needs offers"},
		{"half of an image", "  version: \"1\"\n", "", "image and version are required"},
		{"an API that can be off, with no way to switch it on", "  port: web\n", "  port: web\n  optional: true\n", "optional needs ask"},
		{"a check that listens and also calls", "    must: {at: ready, is: true}\n", "    listens: true\n", "listens needs an api section, and no call"},
		{"a check that listens and also tests a value", "    call: status\n    must: {at: ready, is: true}\n", "    listens: true\n    must: {at: ready, is: true}\n", "read or listens"},
		{"two links with the same name", "connect:\n", "links: [{job: scraper, call: items, each: ., name: name, url: url}, {job: scraper, call: items, each: ., name: name, url: other}]\nconnect:\n", "give this one a name with as"},
		{"a link with the name of a job", "connect:\n", "links: [{job: scraper, call: items, each: ., name: name, url: url}, {job: scraper, as: database, call: items, each: ., name: name, url: other}]\nconnect:\n", "and not a job"},
		{"a database link without settings", "connect:\n", "links: [{job: database, call: items, each: ., name: name, url: url}]\nconnect:\n", "a link to a database has settings"},
		{"settings that lead to another app", "connect:\n", "links: [{job: media-server, settings: {host: [{env: HOST}], usual_port: 1}}]\nconnect:\n", "a link to a database has settings"},
		{"a database without its usual port", "connect:\n", "links: [{job: database, settings: {host: [{env: HOST}]}}]\nconnect:\n", "needs host and usual_port"},
		{"a login for a database outside the app's folders", "connect:\n", "links: [{job: database, settings: {host: [{env: HOST}], usual_port: 1, hidden: [{file: /etc/shadow, format: json, at: key}]}}]\nconnect:\n", "not inside run.folders"},
		{"a database that is found twice", "connect:\n", "links: [{job: database, call: items, settings: {host: [{env: HOST}], usual_port: 1}}]\nconnect:\n", "settings take the place of call"},
		{"too much about what the app is for", "what: Watch films and TV", "what: Watch films and TV on every screen you have", "at most 6 words"},
		{"a check with a name that the engine uses", "- id: tunnel", "- id: network", "id is taken"},
		{"too much about what the app is for", "what: Watch films and TV", "what: Watch films and TV on every screen you have", "at most 6 words"},
		{"a short sentence that isn't", "ok: Items are fine, ", "ok: All of the items that it has are fine today, ", "at most 8 words"},
		{"a short sentence about notes, without notes", "    note: {only: [{at: old, is: true}], say: \"{name} is old.\", minor: true}\n", "", "short.note needs a note"},
		{"a private image that doesn't say what the token can do", "  ports: {web: 80}\n", "  ports: {web: 80}\n" + strings.Replace(signIn, "note: It opens everything., ", "", 1), "run.sign_in needs"},
		{"a loading app that doesn't say how it shows", "    healthy: true\n", "    healthy: true\n    loading: {say: It is still loading.}\n", "loading needs status or when"},
		{"a loading app that shows it in two ways", "    healthy: true\n", "    healthy: true\n    loading: {status: 503, when: {at: tunnel, is: soon}, say: It is still loading.}\n", "loading needs status or when"},
		{"a loading app that refuses a login", "    healthy: true\n", "    healthy: true\n    loading: {status: 401, say: It is still loading.}\n", "isn't about a login"},
		{"a loading app with nothing short to say", "    healthy: true\n", "    healthy: true\n    loading: {status: 503, say: It is still loading everything that you ever added to it.}\n", "loading needs a short sentence"},
		{"a loading app in a list", "    short: {ok: Items", "    loading: {status: 503, say: It is still loading.}\n    short: {ok: Items", "no paths or each"},
		{"a sentence for a refusal that a key could end", "    healthy: true\n", "    healthy: true\n    refused: {say: It shows that to nobody.}\n", "refused is only for an app without a key"},
		{"a refusal with nothing to say", "    healthy: true\n", "    healthy: true\n    refused: {short: Nobody can see it}\n", "refused needs a sentence"},
		{"a refusal with nothing short to say", "    healthy: true\n", "    healthy: true\n    refused: {say: It shows that only to a person who has signed in to it.}\n", "refused needs a short sentence"},
		{"a media server with a source", "job: media-server", "job: media-server\nsource: debrid", "no other app does"},
		{"a mount that downloads", "job: media-server", "job: stream-mount\nsource: torrents", "one that streams"},
		{"a topic that the page doesn't have", "    down: true\n", "    down: true\n    topic: weather\n", "topic must be one of"},
		{"an account that Croft can't tell from others", ", ours: [{at: made, is: croft}]", "", "undo and ours go together"},
		{"an account that nothing finds", `same: [{at: name, is: "{login.name}"}], `, "", "undo needs same"},
		{"an account that undo only reads", "undo: remove, ours", "undo: items, ours", `"items" must have effect change`},
		{"a form with nothing in it", `form: true, body: {name: "{login.name}"}`, "form: true", "form needs post and a body"},
		{"what comes next, without what plays", good[strings.Index(good, "playing:"):strings.Index(good, "next:")], "", "next needs playing"},
		{"what comes next, from a call that changes the app", "  after: items\n", "  after: add\n", `"add" must have effect none`},
		{"what comes next, from a call that reads media", "  new: items\n", "  new: file\n", "reads media"},
		{"a film read with a call that doesn't read one", "  read: file\n", "  read: items\n", "must be marked reads_media"},
		{"a time with no unit", "  second: 1000\n", "", "id, series, at, length and second are required"},
		{"a place that somebody left, and no call for it", "episode: number}", "episode: number, stopped: at}", "stopped and item.stopped go together"},
		{"a cache in an app that streams nothing", "next:\n", keepsFilms[1:] + "next:\n", "keeps is only for an app that streams"},
		{"a flag for a key", "{file: /config/app.json, format: json, at: key}", "{file: /config/app.json, format: json, at: key, flag: key}", "flag is only for a setting in keeps"},
		{"a port in a flag of a file", "  port: web\n", "  port: web\n  port_in: [{file: /config/app.json, format: json, at: args, flag: port}]\n", "flag is only for a setting in keeps"},
		{"a port in a flag that is also a variable", "  port: web\n", "  port: web\n  port_in: [{flag: port, env: PORT}]\n", "set flag or env"},
		{"a speed without a pace", "values: {fastest: 3, balanced: 2, light: null}", "values: {fastest: 3, balanced: 2}", "values has nothing for light"},
		{"a speed with another pace", "values: {fastest: 3, balanced: 2, light: null}", "values: {fastest: 3, balanced: 2, light: null, warp: 9}", "values can only have"},
		{"a speed that nobody changes", "    by_hand: Set it in your Compose file\n", "", "set save, or by_hand"},
		{"a speed that a call to look saves", "at: ahead\n    save: add", "at: ahead\n    save: items", `"items" must have effect change`},
		{"a speed in two places", "option: --cache", "option: --cache\n    call: items\n    at: cache", "takes the place of call"},
		{"an entry without a name", "    which: id\n    title: name\n    at: ahead", "    which: id\n    at: ahead", "each, which and title go together"},
		{"a usual value of an entry", "    values: {fastest: 3,", "    usual: 1\n    values: {fastest: 3,", "usual needs save"},
		{"connections without a provider", "host: host, at: most", "at: most", "connections needs each, host and save"},
		{"a second call that isn't listed", "    refresh: recheck\n", "    then: secret\n", `no call named "secret"`},
		{"a second call that changes the app", "    refresh: recheck\n", "    then: remove\n", `"remove" must have effect none`},
		{"a second call that reads media", "    refresh: recheck\n", "    then: file\n", "then can't read media"},
		{"a second call with no list", "    call: status\n    must: {at: ready, is: true}\n", "    call: status\n    then: progress\n    must: {at: ready, is: true}\n", "then needs each"},
		{"a second call about nothing in the list", "    refresh: recheck\n", "    then: status\n", "then needs a call with a placeholder"},
		{"a number of hours that isn't one", "{at: ready, is: true}", "{at: ready, within_hours: -1}", "set one of is"},
		{"no answer from a call that changes the app", "add: {post: /links,", "add: {post: /links, blank: true,", "blank is only for a get"},
		{"a look at the other app that changes something", "{call: add, undo: remove}", "{call: add, undo: remove, look: {call: add, each: ., only: [{at: id, is: 1}]}}", `"add" must have effect none`},
		{"a look at the other app that isn't a post", "{call: add, undo: remove}", "{call: add, undo: remove, look: {call: items, each: ., only: [{at: id, is: 1}]}}", "look needs a post"},
		{"a look at the other app that picks nothing", "{call: add, undo: remove}", "{call: add, undo: remove, look: {call: items}}", "look needs each and only"},
		{"a key in two places", "  header: X-Key\n", "  header: X-Key\n  param: apikey\n", "param needs key"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !strings.Contains(good, tt.old) {
				t.Fatalf("the good pack doesn't contain %q", tt.old)
			}
			_, err := pack.Parse([]byte(strings.Replace(good, tt.old, tt.new, 1)))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got error %v, want one containing %q", err, tt.want)
			}
		})
	}
}

func TestParseKeeps(t *testing.T) {
	mount := func(keeps string) error {
		_, err := pack.Parse([]byte(strings.Replace(good, "job: media-server", "job: download-client\nsource: debrid", 1) + keeps))
		return err
	}
	// The rest of the good pack is for a media server, and these are its mistakes.
	usual := mount("").Error()
	if err := mount(keepsFilms); err.Error() != usual {
		t.Errorf("got %v", err)
	}
	for _, tt := range []struct{ name, old, new, want string }{
		{"nothing about how long", "    for: {at: hours, unit: h, usual: 1h}\n    fleeting: true\n", "", "say for how long, or that it is fleeting"},
		{"a value to test that isn't there", ", is: full}", "}", "is is missing"},
		{"an answer that nobody asks for", "    call: status\n    only: [{at: cache, is: true}]\n", "", "at needs a call"},
		{"a call without a test", "    only: [{at: cache, is: true}]\n", "", "call and only go together"},
		{"a setting outside the app's folders", "/config/app.json", "/etc/shadow", "not inside run.folders"},
		{"a flag that is also a variable", "{flag: cache}", "{flag: cache, env: CACHE}", "set flag or env"},
	} {
		if err := mount(strings.Replace(keepsFilms, tt.old, tt.new, 1)); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: got %v", tt.name, err)
		}
	}
}

// An app that only reads a folder needs it to be there too.
func TestParseMakesAFolderToRead(t *testing.T) {
	if _, err := pack.Parse([]byte(strings.Replace(good, "  ports: {web: 80}\n", "  ports: {web: 80}\n  makes: [library/films]\n", 1))); err != nil {
		t.Error(err)
	}
}

func TestLoadRejectsAPackInTheWrongFolder(t *testing.T) {
	_, err := pack.Load(fstest.MapFS{"other/pack.yaml": {Data: []byte(good)}})
	if err == nil || !strings.Contains(err.Error(), "must match its folder") {
		t.Errorf("got error %v", err)
	}
}

func TestLoadRejectsAnEmptyFolder(t *testing.T) {
	if _, err := pack.Load(fstest.MapFS{}); err == nil {
		t.Error("got no error for a folder with no packs")
	}
}

func TestTopicOf(t *testing.T) {
	p, err := pack.Parse([]byte(good))
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []pack.Topic{pack.Running, pack.Reports, pack.Connections} {
		if got := p.TopicOf(p.Checks[i]); got != want {
			t.Errorf("%s is about %q, want %q", p.Checks[i].ID, got, want)
		}
	}
	folders := pack.Check{ID: "folders", After: []string{"answers"}, Paths: "path"}
	p.Checks = append(p.Checks, folders)
	for want, k := range map[pack.Topic]pack.Check{
		pack.Playback: {Read: "file", After: []string{"folders"}},
		pack.Storage:  {After: []string{"answers", "folders"}},
		pack.Accounts: {After: []string{"answers"}, Topic: pack.Accounts},
	} {
		if got := p.TopicOf(k); got != want {
			t.Errorf("%+v is about %q, want %q", k, got, want)
		}
	}
}

func TestParseEnvFile(t *testing.T) {
	with := func(path string) error {
		_, err := pack.Parse([]byte(strings.Replace(loads, "  folders: {config: /config}\n", "  folders: {config: /config}\n  env_file: "+path+"\n", 1)))
		return err
	}
	if err := with("/config/app.yml"); err != nil {
		t.Error(err)
	}
	if err := with("/config/other.env"); err == nil || !strings.Contains(err.Error(), "run.env_file must be the path of one of run.files") {
		t.Errorf("Croft never makes this file: %v", err)
	}
}

// finder is an app that can search for one film again.
const finder = `format: 1
id: finder
name: Finder
what: Finds films
job: film-manager
recognise: {images: ["*/finder"]}
run:
  image: example.org/finder
  version: "1"
  digest: sha256:0000000000000000000000000000000000000000000000000000000000000000
  ports: {web: 80}
api: {port: web}
calls:
  films: {get: /films, effect: none}
  film: {get: "/films/{id}", effect: none}
  again: {post: /jobs, body: {name: Search, ids: ["{id}"]}, effect: change, why: Searches for one film.}
  add: {post: /films, body: {name: New}, effect: change, why: Adds a film.}
checks:
  - {id: answers, call: films, must: {at: ., exists: true}, ok: It answers., broken: It isn't answering.}
follow:
  - call: films
    each: .
    ids: {tmdb: {at: tmdb}}
    titles: [title]
    year: year
    file: path
    has: "It has {item}."
    lacks: {say: "It doesn't have {item}."}
    search: {call: again, one: film, id: id, took: {at: state, is: queued}, refusal: error, say: Search again.}
    stops:
      - {search: true, short: Nothing found yet, say: "It hasn't found {item}."}
`

func TestParseSearch(t *testing.T) {
	p, err := pack.Parse([]byte(finder))
	if err != nil {
		t.Fatal(err)
	}
	if how := p.Follow[0]; how.Search == nil || how.Search.Call != "again" || !how.Stops[0].Search {
		t.Errorf("got %+v", how)
	}
	for _, tt := range []struct{ name, old, new, want string }{
		{"a search that changes nothing", "call: again", "call: films", `"films" must have effect change`},
		{"a search for no item in particular", "call: again", "call: add", "with {id} in its body"},
		{"an item that can't be looked up by itself", "one: film,", "one: films,", "must have {id} in its path"},
		{"an item looked up with a call that changes the app", "one: film,", "one: again,", `"again" must have effect none`},
		{"nothing that says the app took it", "took: {at: state, is: queued}, ", "", "id, took and say are required"},
		{"a step that names the item", "say: Search again.", "say: \"Search for {item}.\"", "can't name the item"},
		{"a stop with a search that isn't there", "    search: {call: again, one: film, id: id, took: {at: state, is: queued}, refusal: error, say: Search again.}\n", "", "search goes together"},
		{"a search that no stop offers", "search: true, ", "", "search goes together"},
	} {
		if !strings.Contains(finder, tt.old) {
			t.Fatalf("the finder doesn't contain %q", tt.old)
		}
		if _, err := pack.Parse([]byte(strings.Replace(finder, tt.old, tt.new, 1))); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: got %v, want %q", tt.name, err, tt.want)
		}
	}
}
