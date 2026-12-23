package setup

import (
	"cmp"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// Questions are all of them, in the order of the page.
var Questions = []pack.Question{
	{
		Ask: pack.UsenetProvider, Name: "Your usenet provider", What: "your usenet provider", Many: true,
		Say: "These are in the welcome email from your provider, or on its website under your account.",
		Fields: []pack.Field{
			{ID: "address", Name: "Server address", Note: "Croft uses an encrypted connection, on port 563. For another port, add it, as in news.example.com:443. Port 119 has no encryption."},
			{ID: "name", Name: "Username"},
			{ID: "password", Name: "Password", Secret: true},
			{ID: "connections", Name: "Connections allowed", Note: "A number your provider gives you. If you can't find it, leave 10.", Usual: "10"},
		},
	},
	{
		Ask: pack.UsenetIndexer, Name: "Your usenet indexer", What: "your usenet indexer", Many: true,
		Say: "The site you search. Look on your account page there for something called an API key.",
		Fields: []pack.Field{
			{ID: "address", Name: "Web address"},
			{ID: "key", Name: "API key", Secret: true},
		},
	},
	{
		Ask: pack.ScraperSite, Name: "Your scraper", What: "your scraper", Many: true,
		Say: "A scraper that somebody else runs, and that has a Torznab address.",
		Fields: []pack.Field{
			{ID: "address", Name: "Web address"},
			{ID: "key", Name: "API key", Secret: true},
		},
	},
	{
		Ask: pack.Login, Name: "One login for your apps", What: "your login",
		Say: "Make one up. Croft sets it in every app that asks for one, and then forgets it.",
		Fields: []pack.Field{
			{ID: "name", Name: "Name"},
			{ID: "password", Name: "New password", Note: "At least 8 characters.", Secret: true},
		},
	},
}

// An account is one that a person typed.
type account struct {
	ask pack.Ask
	// what names it in a sentence.
	what string
	// at is its address in croft.yaml. A login has none.
	at string
	// role is what the person said about a provider. It can be empty.
	role string
	// values are what a pack can fill in, without the secrets.
	values map[string]any
	// allowed is how many connections all the apps together can have.
	allowed int
}

// The roles of a provider. An app asks a backup only for what the main one doesn't have.
const (
	roleField = "role"
	mainRole  = "main"
	backup    = "backup"
)

// accounts checks what a person typed. The names in it are such as
// "login.password", or "usenet-provider@example.password" for one of several.
// An account that is left out is no mistake, but half of one is.
func (s *Stack) accounts(typed map[string]string, known pack.Known) error {
	s.typedIn, s.own = nil, map[string]any{}
	questions := s.questions()
	var errs []error
	found := map[string]map[string]string{} // By the name without the field.
	for name, value := range typed {
		of, field, _ := strings.Cut(name, ".")
		ask, id, several := strings.Cut(of, "@")
		i := slices.IndexFunc(questions, func(q pack.Question) bool { return string(q.Ask) == ask })
		if i < 0 || several && !canBe(questions[i], id, known) || !asksFor(questions[i], field) {
			errs = append(errs, fmt.Errorf("croft doesn't ask for %.80q", name))
			continue
		}
		if found[of] == nil {
			found[of] = map[string]string{}
		}
		found[of][field] = value
	}
	debrid := debridOf(questions, found)
	for _, q := range questions {
		for _, id := range ids(q, found, known) {
			a, err := readAccount(q, id, found[nameOf(q, id)], known, debrid)
			switch {
			case err != nil:
				errs = append(errs, err)
			case a == nil: // The person left it out.
			case !slices.Contains(pack.Asks, q.Ask): // Only one app asks this.
				for field, value := range a.values {
					s.own[string(q.Ask)+"."+field] = value
				}
			case len(s.takers(q.Ask)) == 0:
				errs = append(errs, fmt.Errorf("none of these apps needs %s", q.What))
			case q.Many && slices.ContainsFunc(s.typedIn, func(b account) bool { return b.ask == a.ask && b.at == a.at }):
				errs = append(errs, fmt.Errorf("%s is there twice", a.what))
			default:
				s.typedIn = append(s.typedIn, *a)
			}
		}
	}
	mains := slices.DeleteFunc(slices.Clone(s.typedIn), func(a account) bool { return a.role != mainRole })
	if len(mains) > 1 {
		errs = append(errs, fmt.Errorf("%s and %s can't both be the main one. Choose backup for the others", mains[0].what, mains[1].what))
	}
	// The main one goes first.
	slices.SortStableFunc(s.typedIn, func(a, b account) int {
		if a.ask != b.ask || (a.role == mainRole) == (b.role == mainRole) {
			return 0
		}
		if a.role == mainRole {
			return -1
		}
		return 1
	})
	return errors.Join(errs...)
}

func asksFor(q pack.Question, field string) bool {
	return q.Ask == pack.UsenetProvider && field == roleField || slices.ContainsFunc(q.Fields, func(f pack.Field) bool { return f.ID == field })
}

var otherID = regexp.MustCompile(`^` + pack.Other + `(-([2-9]|[1-9][0-9]))?$`)

// canBe reports whether id can stand after the @ in a name.
func canBe(q pack.Question, id string, known pack.Known) bool {
	return q.Many && (otherID.MatchString(id) || knownService(known, q.Ask, id) != nil)
}

func knownService(known pack.Known, ask pack.Ask, id string) *pack.Service {
	i := slices.IndexFunc(known[ask], func(s pack.Service) bool { return s.ID == id })
	if i < 0 {
		return nil
	}
	return &known[ask][i]
}

// nameOf is what the names of the fields start with.
func nameOf(q pack.Question, id string) string {
	if id == "" {
		return string(q.Ask)
	}
	return string(q.Ask) + "@" + id
}

// ids lists the ones that somebody typed something for, in a fixed order: the
// one without an ID, those that Croft knows, and the others.
func ids(q pack.Question, found map[string]map[string]string, known pack.Known) []string {
	all := []string{""}
	for _, s := range known[q.Ask] {
		all = append(all, s.ID)
	}
	for i := 1; i < 100; i++ {
		if i == 1 {
			all = append(all, pack.Other)
		} else {
			all = append(all, fmt.Sprintf("%s-%d", pack.Other, i))
		}
	}
	return slices.DeleteFunc(all, func(id string) bool { return found[nameOf(q, id)] == nil })
}

// debridField is what a pack calls the field in which a person picks their debrid service.
const debridField = "service"

// debridOf is the ID of the debrid service that the person picked for one of the apps.
func debridOf(questions []pack.Question, found map[string]map[string]string) string {
	for _, q := range questions {
		if service := found[string(q.Ask)][debridField]; service != "" {
			return service
		}
	}
	return ""
}

// readAccount checks one account. It returns nil if there is nothing in it. debrid
// is the person's debrid service, because a scraper can have an address for each.
func readAccount(q pack.Question, id string, typed map[string]string, known pack.Known, debrid string) (*account, error) {
	var values map[string]string
	what := q.What
	has := knownService(known, q.Ask, id)
	if has != nil {
		values, what = has.Values, q.What+" "+has.Name
	}
	all, empty, missing := map[string]string{}, true, []string{}
	for _, f := range q.Fields {
		always, ok := values[f.ID]
		if has != nil && len(has.Feeds) > 0 && f.ID == "address" {
			always = has.For(debrid)
		}
		all[f.ID] = cmp.Or(typed[f.ID], always)
		empty = empty && typed[f.ID] == ""
		// Croft can't know whether a site that it doesn't know wants a key.
		if all[f.ID] == "" && !ok && !f.Optional && (has != nil || q.Ask != pack.UsenetIndexer || f.ID != "key") {
			missing = append(missing, lower(f.Name))
		}
	}
	if empty && (has == nil || len(missing) > 0) {
		return nil, nil
	}
	if has != nil && len(has.Feeds) > 0 && all["address"] == "" {
		return nil, fmt.Errorf("%s has an address for each debrid service, and none for the one that you picked", what)
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("%s has no %s", what, strings.Join(missing, " and no "))
	}
	role := typed[roleField]
	if role != "" && role != mainRole && role != backup {
		return nil, fmt.Errorf("%s can only be main or backup", what)
	}
	a, err := read(q, nameOf(q, id), all)
	if err != nil {
		return nil, fmt.Errorf("croft can't use %s. %w", what, err)
	}
	a.what, a.role = what, role
	if q.Many {
		title := fmt.Sprint(a.values["host"])
		if has != nil {
			title = has.Name
		} else if id != "" {
			a.what += " " + title
		}
		a.values["title"] = title
	}
	return a, nil
}

func (s Stack) takesAccount(p pack.Pack, ask pack.Ask) bool {
	if len(s.only) > 0 && !slices.Contains(s.only, p.ID) {
		return false
	}
	return ask == pack.UsenetProvider && p.Run.Also != nil || slices.ContainsFunc(s.accountsOf(p), func(a pack.Account) bool { return a.Ask == ask })
}

// read turns what somebody typed into what a pack can use. name is what the
// placeholders for its secrets start with. An error never repeats what somebody typed.
func read(q pack.Question, name string, typed map[string]string) (*account, error) {
	a := &account{ask: q.Ask, values: map[string]any{}}
	for _, f := range q.Fields {
		value := typed[f.ID]
		if err := checkTyped(f.Name, value); err != nil {
			return nil, err
		}
		if len(f.Options) > 0 && value != "" && !slices.ContainsFunc(f.Options, func(o pack.Option) bool { return o.ID == value }) {
			return nil, fmt.Errorf("the %s must be one of those that Croft lists", lower(f.Name))
		}
		if value != "" && !slices.Contains(pack.Asks, q.Ask) && !plainText.MatchString(value) {
			return nil, fmt.Errorf("the %s has a character that Croft can't use", lower(f.Name))
		}
		a.values[f.ID] = value
		if f.Secret && value != "" {
			a.values[f.ID] = engine.Typed(name + "." + f.ID)
		}
	}
	switch q.Ask {
	case pack.Login:
		if err := checkPassword(typed["password"]); err != nil {
			return nil, err
		}
		if !loginName.MatchString(typed["name"]) {
			return nil, errors.New("the name can have letters, numbers, spaces and any of these: - _ . ' @ +")
		}
		a.values["email"] = emailFor(typed["name"])
	case pack.UsenetIndexer, pack.ScraperSite:
		address, host, err := readIndexer(typed["address"])
		if err != nil {
			return nil, err
		}
		a.at, a.values["address"], a.values["host"] = address, address, host
	case pack.UsenetProvider:
		n, err := strconv.Atoi(typed["connections"])
		if err != nil || n < 1 || n > 500 {
			return nil, errors.New("the connections allowed must be a number from 1 to 500")
		}
		host, port := typed["address"], 563
		if name, number, err := net.SplitHostPort(host); err == nil && !strings.Contains(host, "/") {
			host = name
			if port, err = strconv.Atoi(number); err != nil || port < 1 || port > 65535 {
				return nil, errors.New("the server address has a port that isn't a number from 1 to 65535")
			}
		}
		if host, err = readServer(host); err != nil {
			return nil, err
		}
		a.at, a.allowed = host, n
		a.values["host"], a.values["port"], a.values["encrypted"], a.values["id"] = host, port, port != plainNews, serverID(host)
	}
	return a, nil
}

// emailFor is the name for an app that takes only an email address. Nobody gets
// mail at an address that ends in .invalid, https://www.rfc-editor.org/rfc/rfc6761#section-6.4.
func emailFor(name string) string {
	if realEmail.MatchString(name) {
		return name
	}
	words := notInEmail.Split(name, -1)
	words = slices.DeleteFunc(words, func(word string) bool { return word == "" })
	return strings.ToLower(cmp.Or(strings.Join(words, "."), "me")) + "@croft.invalid"
}

var (
	realEmail  = regexp.MustCompile(`^[A-Za-z0-9_+-]+(\.[A-Za-z0-9_+-]+)*@[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)+$`)
	notInEmail = regexp.MustCompile(`[^A-Za-z0-9_+-]+`)
)

func checkPassword(password string) error {
	if len([]rune(password)) < 8 {
		return errors.New("the new password needs at least 8 characters")
	}
	return checkTyped("New password", password)
}

// checkTyped refuses what no field can have.
func checkTyped(name, value string) error {
	if len(value) > 500 || strings.ContainsFunc(value, unicode.IsControl) || strings.TrimSpace(value) != value {
		return fmt.Errorf("the %s has a space at the start or the end, a line break, or more than 500 characters", lower(name))
	}
	return nil
}

// readIndexer checks the web address of an indexer.
func readIndexer(address string) (clean, host string, err error) {
	at, err := url.Parse(address)
	if err != nil || at.Scheme != "https" && at.Scheme != "http" || at.Hostname() == "" || at.User != nil || at.RawQuery != "" || at.Fragment != "" {
		return "", "", errors.New("the web address must be such as https://indexer.example.com, without a key in it")
	}
	return strings.TrimRight(address, "/"), at.Hostname(), nil
}

// readServer checks the name of a provider's server.
func readServer(host string) (string, error) {
	if !serverName.MatchString(host) {
		return "", errors.New("the server address must be a name such as news.example.com, without https:// in front")
	}
	return strings.ToLower(host), nil // The apps do the same.
}

// serverID is a UUID for a provider, for an app that wants one from the caller.
// It is always the same for the same server, so Croft knows its own entry again.
func serverID(host string) string {
	sum := sha256.Sum256([]byte("croft usenet-provider " + host))
	sum[6], sum[8] = sum[6]&0x0f|0x80, sum[8]&0x3f|0x80 // Version 8, https://www.rfc-editor.org/rfc/rfc9562#section-5.8.
	return fmt.Sprintf("%x-%x-%x-%x-%x", sum[:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16])
}

// plainText has no character that means something in a settings file.
var plainText = regexp.MustCompile(`^[A-Za-z0-9_.~+/=:@-]+$`)

// loginName is what every app takes that makes a login from it.
var loginName = regexp.MustCompile(`^[\p{L}\p{N}\-_'@+ .]*[\p{L}\p{N}\-_'@+]$`)

// lower writes a field's name as it is in a sentence. "API key" stays as it is.
func lower(name string) string {
	first, _, _ := strings.Cut(name, " ")
	if first[1:] != strings.ToLower(first[1:]) {
		return name
	}
	return strings.ToLower(name[:1]) + name[1:]
}

// plainNews is the port for usenet without encryption. Everything else is
// encrypted, so a wrong guess can't send a password that others can read.
// See https://www.iana.org/assignments/service-names-port-numbers.
const plainNews = 119

var serverName = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$`)

// typedAccounts lists the steps that put the accounts in the apps.
func (s Stack) typedAccounts() ([]engine.Step, error) {
	var steps []engine.Step
	for _, a := range s.typedIn {
		takers := s.takers(a.ask)
		for i, p := range takers {
			for _, how := range s.accountsOf(p) {
				if how.Ask != a.ask || how.Session != nil || how.Refuses != nil { // firstLogins has those.
					continue
				}
				e, err := s.with(a, i, len(takers)).accountEntry(p, how, s.called(a))
				if err != nil {
					return nil, err
				}
				e.Again = slices.Contains(s.before[a.ask], a.at)
				steps = append(steps, engine.Step{Do: engine.Add, Container: s.container(p), Entry: &e})
			}
		}
	}
	return steps, nil
}

// takers are the apps that use an account.
func (s Stack) takers(ask pack.Ask) []pack.Pack {
	return slices.DeleteFunc(slices.Clone(s.Apps), func(p pack.Pack) bool { return !s.takesAccount(p, ask) })
}

// with returns the stack with the values of one account, for the app with this
// number among the ones that take it. A provider allows a number of connections
// for all of them together, so each app gets an equal share, and the first ones
// get what is left over.
func (s Stack) with(a account, app, apps int) Stack {
	values := maps.Clone(a.values)
	if a.ask == pack.UsenetProvider {
		share := a.allowed / apps
		if app < a.allowed%apps {
			share++
		}
		values["connections"], values["priority"] = share, 1
		if s.isMain(a) {
			values["priority"] = 0
		}
	}
	if a.ask == pack.UsenetIndexer || a.ask == pack.ScraperSite {
		values["label"] = s.label(a)
	}
	return s.filling(a.ask, values)
}

// label is a name for a site that no other one in the stack has. That is its host,
// or the whole address if an earlier one has the same host.
func (s Stack) label(a account) any {
	for _, at := range s.listed[a.ask] {
		if at == a.at {
			break
		}
		if _, host, _ := readIndexer(at); host == a.values["host"] {
			return a.at
		}
	}
	return a.values["host"]
}

// filling returns the stack with these values for what a pack can fill in.
func (s Stack) filling(ask pack.Ask, values map[string]any) Stack {
	s.answers = map[string]any{}
	for field, value := range values {
		s.answers[string(ask)+"."+field] = value
	}
	return s
}

func (s Stack) accountEntry(p pack.Pack, how pack.Account, what string) (engine.Entry, error) {
	var peer *pack.Pack
	if how.Through != "" {
		peer = s.offering(p, how.Through)
		what = peer.Name
	}
	e, err := s.entry(p, how.Call, "", what, how.List, how.Each, how.Same, peer)
	if err != nil {
		return e, err
	}
	if peer != nil {
		e.KeyOf, e.Needs = "", append(e.Needs, s.container(*peer)) // It takes the login, and no key.
	}
	e.Asked, e.Patch, e.Form = true, p.Calls[how.Call].Patch, p.Calls[how.Call].Form
	if how.Try != nil {
		body, err := s.body(p, how.Try.Call, nil)
		if err != nil {
			return e, err
		}
		call := p.Calls[how.Try.Call]
		e.Try = &engine.Try{Post: call.Address(), Body: body, Form: call.Form, Wrong: how.Try.Wrong, Must: how.Try.Must}
	}
	return e, s.removal(p, how, &e)
}

// removal fills in how to take an account out of p again, if the pack says how.
func (s Stack) removal(p pack.Pack, how pack.Account, e *engine.Entry) error {
	if how.Undo == "" {
		return nil
	}
	var err error
	if e.Ours, err = s.tests(p, how.Ours, nil); err != nil {
		return err
	}
	call := p.Calls[how.Undo]
	if e.Delete = call.Delete; e.Delete != "" {
		return nil
	}
	body, err := s.body(p, how.Undo, nil)
	if err != nil {
		return err
	}
	e.Drop = &engine.Drop{Method: http.MethodPost, Path: call.Address(), Body: body, Form: call.Form}
	if call.Patch != "" {
		e.Drop.Method = http.MethodPatch
	}
	return nil
}

func (s Stack) answered(ask pack.Ask) bool {
	return slices.ContainsFunc(s.typedIn, func(a account) bool { return a.ask == ask })
}
