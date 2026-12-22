package setup

import (
	"errors"
	"fmt"
	"net"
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
		Ask: pack.UsenetProvider, Name: "Your usenet provider", What: "your usenet provider",
		Say: "These are in the welcome email from your provider, or on its website under your account.",
		Fields: []pack.Field{
			{ID: "address", Name: "Server address", Note: "Croft uses an encrypted connection, on port 563. For another port, add it, as in news.example.com:443. Port 119 has no encryption."},
			{ID: "name", Name: "Username"},
			{ID: "password", Name: "Password", Secret: true},
			{ID: "connections", Name: "Connections allowed", Note: "A number your provider gives you. If you can't find it, leave 10.", Usual: "10"},
		},
	},
	{
		Ask: pack.UsenetIndexer, Name: "Your usenet indexer", What: "your usenet indexer",
		Say: "The site you search. Look on your account page there for something called an API key.",
		Fields: []pack.Field{
			{ID: "address", Name: "Web address"},
			{ID: "key", Name: "API key", Secret: true},
		},
	},
	{
		Ask: pack.Login, Name: "Your login", What: "your login",
		Say: "Make one up. Croft makes this account in the apps that need one before they work.",
		Fields: []pack.Field{
			{ID: "name", Name: "Name"},
			{ID: "password", Name: "New password", Note: "At least 8 characters.", Secret: true},
		},
	},
}

func question(ask pack.Ask) pack.Question {
	return Questions[slices.IndexFunc(Questions, func(q pack.Question) bool { return q.Ask == ask })]
}

// accounts checks what a person typed. The names in it are such as
// "login.password". An account that is left out is no mistake, but half of one is.
func (s *Stack) accounts(typed map[string]string) error {
	s.answers = map[string]any{}
	var errs []error
	for name := range typed {
		ask, field, _ := strings.Cut(name, ".")
		if !slices.ContainsFunc(s.questions(), func(q pack.Question) bool {
			return string(q.Ask) == ask && slices.ContainsFunc(q.Fields, func(f pack.Field) bool { return f.ID == field })
		}) {
			errs = append(errs, fmt.Errorf("croft doesn't ask for %q", name))
		}
	}
	for _, q := range s.questions() {
		values, missing := map[string]string{}, []string{}
		for _, f := range q.Fields {
			if value := typed[string(q.Ask)+"."+f.ID]; value != "" {
				values[f.ID] = value
			} else if !f.Optional {
				missing = append(missing, lower(f.Name))
			}
		}
		if len(values) == 0 {
			continue
		}
		if len(missing) > 0 {
			errs = append(errs, fmt.Errorf("%s has no %s", q.What, strings.Join(missing, " and no ")))
			continue
		}
		if slices.Contains(pack.Asks, q.Ask) && !slices.ContainsFunc(s.Apps, func(p pack.Pack) bool { return takesAccount(p, q.Ask) }) {
			errs = append(errs, fmt.Errorf("none of these apps needs %s", q.What))
			continue
		}
		read, err := read(q, values)
		if err != nil {
			errs = append(errs, fmt.Errorf("croft can't use %s. %w", q.What, err))
			continue
		}
		for field, value := range read {
			s.answers[string(q.Ask)+"."+field] = value
		}
	}
	return errors.Join(errs...)
}

func takesAccount(p pack.Pack, ask pack.Ask) bool {
	return slices.ContainsFunc(p.Run.Accounts, func(a pack.Account) bool { return a.Ask == ask })
}

// read turns what somebody typed into what a pack can use. An error never repeats a secret.
func read(q pack.Question, typed map[string]string) (map[string]any, error) {
	values := map[string]any{}
	for _, f := range q.Fields {
		value := typed[f.ID]
		if len(value) > 500 || strings.ContainsFunc(value, unicode.IsControl) || strings.TrimSpace(value) != value {
			return nil, fmt.Errorf("the %s has a space at the start or the end, a line break, or more than 500 characters", lower(f.Name))
		}
		if len(f.Options) > 0 && value != "" && !slices.ContainsFunc(f.Options, func(o pack.Option) bool { return o.ID == value }) {
			return nil, fmt.Errorf("the %s must be one of those that Croft lists", lower(f.Name))
		}
		if value != "" && !slices.Contains(pack.Asks, q.Ask) && !plainText.MatchString(value) {
			return nil, fmt.Errorf("the %s has a character that Croft can't use", lower(f.Name))
		}
		values[f.ID] = value
		if f.Secret {
			values[f.ID] = engine.Typed(string(q.Ask) + "." + f.ID)
		}
	}
	switch q.Ask {
	case pack.Login:
		if len([]rune(typed["password"])) < 8 {
			return nil, errors.New("the new password needs at least 8 characters")
		}
	case pack.UsenetIndexer:
		at, err := url.Parse(typed["address"])
		if err != nil || at.Scheme != "https" && at.Scheme != "http" || at.Hostname() == "" || at.User != nil || at.RawQuery != "" || at.Fragment != "" {
			return nil, errors.New("the web address must be such as https://indexer.example.com, without a key in it")
		}
		values["address"], values["host"] = strings.TrimRight(typed["address"], "/"), at.Hostname()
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
		if !serverName.MatchString(host) {
			return nil, errors.New("the server address must be a name such as news.example.com, without https:// in front")
		}
		values["host"], values["port"], values["encrypted"], values["connections"] = host, port, port != plainNews, n
	}
	return values, nil
}

// plainText has no character that means something in a settings file.
var plainText = regexp.MustCompile(`^[A-Za-z0-9_.~+/=:@-]+$`)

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
	for _, q := range Questions {
		if !s.answered(q.Ask) {
			continue
		}
		for _, p := range s.Apps {
			for _, a := range p.Run.Accounts {
				if a.Ask != q.Ask {
					continue
				}
				e, err := s.entry(p, a.Call, "", q.What, a.List, a.Each, a.Same, nil)
				if err != nil {
					return nil, err
				}
				e.Asked, e.Patch = true, p.Calls[a.Call].Patch
				if a.Try != nil {
					body, err := s.body(p, a.Try.Call, nil)
					if err != nil {
						return nil, err
					}
					e.Try = &engine.Try{Post: p.Calls[a.Try.Call].Post, Body: body, Wrong: a.Try.Wrong}
				}
				steps = append(steps, engine.Step{Do: engine.Add, Container: s.container(p), Entry: &e})
			}
		}
	}
	return steps, nil
}

func (s Stack) answered(ask pack.Ask) bool {
	_, ok := s.answers[string(ask)+"."+question(ask).Fields[0].ID]
	return ok
}
