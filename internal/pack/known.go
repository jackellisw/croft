package pack

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"
)

// Known lists the services whose address Croft knows, for each account that it asks for.
type Known map[Ask][]Service

// A Service is one that many people have an account with.
type Service struct {
	ID   string `yaml:"id"`
	Name string `yaml:"name"`
	// Site is what people know it by, such as "example.com".
	Site string `yaml:"site"`
	// Values are the parts of the account that are the same for everyone, by the
	// name of the field. An empty one means that the service has no such thing.
	Values map[string]string `yaml:"values"`
	// Source is the page that gives the address. It isn't for the person.
	Source string `yaml:"source"`
	// The rest is only for a scraper. Short says what it is in a few words, and
	// OnlyFilms that it finds no music and no books.
	Short     string `yaml:"short"`
	OnlyFilms bool   `yaml:"only_films"`
	// Feeds is what goes behind the address for each debrid service, by the ID
	// that the packs use for that service.
	Feeds map[string]string `yaml:"feeds"`
	// Key says how to ask for its key.
	Key *ServiceKey `yaml:"key"`
}

// A ServiceKey has the words for one service's key.
type ServiceKey struct {
	// Name is the title of the question, Why a few words about it, and Say where
	// to get the key.
	Name string `yaml:"name"`
	Why  string `yaml:"why"`
	Say  string `yaml:"say"`
	// Same names a question of an app that wants the same key, so that a person
	// has to type it only once.
	Same Ask `yaml:"same"`
}

// For returns the address for people with this debrid service. It is empty if there is none.
func (s Service) For(debrid string) string {
	if feed := s.Feeds[debrid]; feed != "" {
		return s.Values["address"] + "/" + feed
	}
	return ""
}

// Other is the ID of a service that Croft doesn't know. The next ones are "other-2" and so on.
const Other = "other"

// knownFiles are beside the packs, because several apps use what is in them.
var knownFiles = []string{"usenet.yaml", "scrapers.yaml"}

// LoadKnown reads the services. A password goes to the address in these files, so
// it refuses an address that isn't encrypted, or that comes without its source.
func LoadKnown(fsys fs.FS) (Known, error) {
	all := Known{}
	var errs []error
	for _, file := range knownFiles {
		known, err := loadKnown(fsys, file)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		errs = append(errs, err)
		for ask, services := range known {
			all[ask] = append(all[ask], services...)
		}
	}
	if len(all)+len(errs) == 0 {
		return nil, errors.New("no known services found")
	}
	return all, errors.Join(errs...)
}

func loadKnown(fsys fs.FS, knownFile string) (Known, error) {
	data, err := fs.ReadFile(fsys, knownFile)
	if err != nil {
		return nil, err
	}
	var known Known
	if err := yaml.Load(data, &known, yaml.WithKnownFields()); err != nil {
		return nil, fmt.Errorf("%s: %w", knownFile, err)
	}
	var errs []error
	for _, ask := range slices.Sorted(maps.Keys(known)) {
		seen := map[string]bool{}
		for i, s := range known[ask] {
			if why := s.wrong(ask); why != "" {
				errs = append(errs, fmt.Errorf("%s: %s[%d] %q: %s", knownFile, ask, i, s.ID, why))
			}
			if seen[s.ID] || seen[s.Values["address"]] {
				errs = append(errs, fmt.Errorf("%s: %s[%d] %q is there twice", knownFile, ask, i, s.ID))
			}
			seen[s.ID], seen[s.Values["address"]] = true, true
		}
	}
	return known, errors.Join(errs...)
}

var hostPattern = regexp.MustCompile(`^[a-z0-9-]+(\.[a-z0-9-]+)+$`)

func (s Service) wrong(ask Ask) string {
	address := s.Values["address"]
	switch ask {
	case UsenetProvider: // Without a port, Croft uses the encrypted one.
		if !hostPattern.MatchString(address) {
			return "the address must be only a name, such as news.example.com"
		}
	case UsenetIndexer, ScraperSite:
		if at, err := url.Parse(address); err != nil || at.Scheme != "https" || !hostPattern.MatchString(at.Host) || at.User != nil || at.RawQuery != "" {
			return "the address must start with https:// and hold no key"
		}
	default:
		return "there are no known services for this account"
	}
	if why := s.wrongScraper(ask == ScraperSite); why != "" {
		return why
	}
	source, err := url.Parse(s.Source)
	switch {
	case !idPattern.MatchString(s.ID) || s.ID == Other || strings.HasPrefix(s.ID, Other+"-"):
		return "the ID must have only small letters, digits and -, and not start with other"
	case s.Name == "" || !hostPattern.MatchString(s.Site):
		return "it needs a name, and a site such as example.com"
	case err != nil || source.Scheme != "https":
		return "it needs a source"
	}
	for _, field := range []string{"password", "key"} {
		if s.Values[field] != "" {
			return "a password or a key doesn't belong in this file"
		}
	}
	return ""
}

var feedPattern = regexp.MustCompile(`^[a-z0-9-]+(/[a-z0-9-]+)*$`)

// wrongScraper checks what only a scraper has.
func (s Service) wrongScraper(is bool) string {
	switch k := s.Key; {
	case !is && (s.Short != "" || s.OnlyFilms || s.Feeds != nil || k != nil):
		return "short, only_films, feeds and key are only for a scraper"
	case !is:
	case s.Short == "" || len(s.Feeds) == 0:
		return "a scraper needs short and feeds"
	case k == nil || k.Name == "" || k.Why == "" || k.Say == "" || k.Same != "" && !askPattern.MatchString(string(k.Same)):
		return "a scraper needs key, with a name, why and say"
	default:
		for _, feed := range s.Feeds {
			if !feedPattern.MatchString(feed) {
				return "each of feeds must be the end of an address, such as one/cached"
			}
		}
	}
	return ""
}
