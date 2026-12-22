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
}

// Other is the ID of a service that Croft doesn't know. The next ones are "other-2" and so on.
const Other = "other"

// knownFile is beside the packs, because several apps use what is in it.
const knownFile = "usenet.yaml"

// LoadKnown reads the services. A password goes to the address in this file, so
// it refuses an address that isn't encrypted, or that comes without its source.
func LoadKnown(fsys fs.FS) (Known, error) {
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
	case UsenetIndexer:
		if at, err := url.Parse(address); err != nil || at.Scheme != "https" || !hostPattern.MatchString(at.Host) || at.User != nil || at.RawQuery != "" {
			return "the address must start with https:// and hold no key"
		}
	default:
		return "there are no known services for this account"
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
