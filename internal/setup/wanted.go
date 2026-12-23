// Package setup turns the short file that says what somebody wants into a new
// stack. Everything it knows about an app comes from the app's pack.
package setup

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"

	"github.com/jackellisw/croft/internal/pack"
)

// Format is the version of croft.yaml that this program reads.
const Format = 1

// Wanted is what the user wants, from croft.yaml.
type Wanted struct {
	Format int `yaml:"format"`
	// Folder holds the whole stack: the films, the downloads, and each app's settings.
	Folder string `yaml:"folder"`
	// User is the user and group that own the files, such as "1000:1000".
	User string `yaml:"user"`
	// Timezone is a name such as "Europe/London".
	Timezone string `yaml:"timezone"`
	// Apps are pack IDs.
	Apps []string `yaml:"apps"`
	// Open names the apps that other devices at home can open. Without it,
	// those are the apps that people use themselves.
	Open *[]string `yaml:"open,omitempty"`
	// OpenWithLogin also opens every other app that asks for a login which Croft
	// set. Each stays on this machine until Croft is sure that it does.
	OpenWithLogin bool `yaml:"open_with_login,omitempty"`
	// NoNewDownloads names download clients that keep what they have and get
	// nothing new. This is the step before removing one.
	NoNewDownloads []string `yaml:"no_new_downloads,omitempty"`
	// Accounts lists the addresses of the usenet providers and indexers that
	// Croft put in the apps. The first provider is the main one. Without a list,
	// Croft leaves the apps as they are. It never holds a login.
	Accounts map[pack.Ask][]string `yaml:"accounts,omitempty"`
	// Speed is how much of the server the apps may use. Croft gives it to an app
	// that is new. Without it, a stack keeps the one it has, or gets the fastest.
	Speed pack.Pace `yaml:"speed,omitempty"`
	// Quality is one of the choices of the app that gives the others their quality
	// profiles. Without it, a stack with such an app gets the usual one.
	Quality string `yaml:"quality,omitempty"`
	// Language is the one for subtitles, such as "de" or "pt-BR". Croft gives it
	// to an app that is new. Without it, that is English.
	Language string `yaml:"language,omitempty"`
	// Moved is there if apps came out of a container that held several.
	Moved *Moved `yaml:"moved,omitempty"`
	// Trial is there while somebody tries another media server.
	Trial *Trial `yaml:"trial,omitempty"`
}

// pace is the one that new apps start with.
func (w Wanted) pace() pack.Pace { return cmp.Or(w.Speed, pack.Fastest) }

// A Stack is what somebody wants, with the packs that go with it. It has been
// checked, so Croft can write its Compose file.
type Stack struct {
	Folder   string
	UID, GID int
	Timezone string
	Apps     []pack.Pack
	open     []string
	paused   []string
	wanted   Wanted
	// typed names the apps whose details the user gave Croft.
	typed []string
	// only names the apps that a login is for, if it isn't for all of them.
	only []string
	// stops means that this only ends a trial. The other apps, and above all the
	// first media server, then get no settings at all.
	stops bool
	// goesOn means that this only does what is left of starting one.
	goesOn bool
	// typedIn holds the accounts that the user typed, without the secrets, and
	// answers the values of the one that goes into an app now.
	typedIn []account
	answers map[string]any
	// own holds the answers that only one app asks for, such as "service.key".
	own map[string]any
	// before is wanted.Accounts from before this change, and listed what it is
	// after it. unsure means that the stack may have others.
	before, listed map[pack.Ask][]string
	unsure         bool
	// unlisted means that the user has no croft.yaml yet.
	unlisted bool
	// done is true once the stack is like this, if there is something better to
	// say than that the apps are running.
	done string
	// title says what the plan does, if that isn't just what changes.
	title string
	// These are set if Croft read the stack back from its Compose file. An app
	// that is there keeps its image, its container's name, and its ports on this
	// machine.
	text    string
	images  map[string]string
	names   map[string]string
	outside map[string]int
	// logins are the apps whose first login Croft makes, or made before.
	logins []string
	// owners are the apps that belong to the person's account at the app's maker,
	// and unsigned those for which the person still has to sign in there.
	owners, unsigned []string
	// joins are the apps that get another app's owner as their first login now.
	joins []string
	// home is where other devices at home find this machine. It is empty if Croft
	// can't tell. signs means that the person has signed in, and Croft goes on.
	home  []string
	signs bool
	// closed are the apps that open once they are sure to have a login. opened
	// are those that other devices can open already.
	closed, opened map[string]bool
	// opens means that a login that the person typed is only for the others. made
	// are the apps in the running stack whose first login Croft made before.
	opens bool
	made  []string
	// busy holds the ports on this machine that the stack can't have.
	busy map[int]bool
}

// plainFolder keeps out what has a meaning in a Compose file, such as ":" and "$".
var plainFolder = regexp.MustCompile(`^(/[A-Za-z0-9_.][A-Za-z0-9_. -]*)+$`)

// Read reads croft.yaml. The error lists everything that is wrong with it.
func Read(data []byte, packs []pack.Pack) (Stack, error) {
	var w Wanted
	if err := yaml.Load(data, &w, yaml.WithKnownFields()); err != nil {
		return Stack{}, err
	}
	var all map[string]any
	if err := yaml.Load(data, &all); err != nil {
		return Stack{}, err
	}
	for name, value := range all {
		if value == nil { // Without this, "open:" would mean the same as no "open" at all.
			return Stack{}, fmt.Errorf("%s has nothing after it. For an empty list, write %s: []", name, name)
		}
	}
	return check(w, packs)
}

func check(w Wanted, packs []pack.Pack) (Stack, error) {
	var errs []error
	wrong := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	s := Stack{Folder: w.Folder, Timezone: w.Timezone, paused: w.NoNewDownloads, wanted: w}
	if w.Format != Format {
		wrong("format must be %d", Format)
	}
	if !plainFolder.MatchString(w.Folder) || path.Clean(w.Folder) != w.Folder {
		wrong("folder must be a full path, such as /srv/media, with only letters, digits, spaces and _ . -")
	}
	user, group, _ := strings.Cut(w.User, ":")
	var badUser, badGroup error
	s.UID, badUser = strconv.Atoi(user)
	s.GID, badGroup = strconv.Atoi(group)
	if badUser != nil || badGroup != nil || s.UID < 1 || s.GID < 1 {
		wrong(`user must be the numbers of an ordinary user and group, such as "%d:%d". The command id shows yours`, max(os.Getuid(), 1000), max(os.Getgid(), 1000))
	}
	if _, err := time.LoadLocation(w.Timezone); err != nil || w.Timezone == "" || w.Timezone == "Local" {
		wrong("timezone must be a name such as Europe/London")
	}
	if !pack.KnowsPace(w.pace()) {
		wrong("speed must be one of %v", pack.Paces)
	}
	if w.Language != "" && languages[w.Language] == "" {
		wrong("Croft doesn't know the language %q. It must be a code such as en, de or pt-BR", w.Language)
	}
	if len(w.Apps) == 0 {
		wrong("apps is empty")
	}
	for i, id := range w.Apps {
		at := slices.IndexFunc(packs, func(p pack.Pack) bool { return p.ID == id })
		switch {
		case at < 0:
			wrong("Croft doesn't know the app %q. It can start %s", id, strings.Join(startable(packs), ", "))
		case slices.Contains(w.Apps[:i], id):
			wrong("%s is in the list twice", id)
		case !packs[at].Starts():
			wrong("Croft can check %s, but it can't start it yet", packs[at].Name)
		default:
			s.Apps = append(s.Apps, packs[at])
		}
	}
	for _, id := range w.NoNewDownloads {
		if !slices.ContainsFunc(s.Apps, func(p pack.Pack) bool { return p.ID == id && p.Job == pack.DownloadClient }) {
			wrong("no_new_downloads names %q, which isn't a download client in apps", id)
		}
	}
	errs = append(errs, w.Moved.check()...)
	var badAccounts error
	if s.wanted.Accounts, badAccounts = checkListed(w.Accounts); badAccounts != nil {
		errs = append(errs, badAccounts)
	}
	s.listed = s.wanted.Accounts
	if len(errs) == 0 { // An app that Croft doesn't know could be the one that is missing.
		errs = append(errs, s.missing(packs)...)
		if err := s.checkQuality(packs); err != nil {
			errs = append(errs, err)
		}
		if err := s.checkTrial(); err != nil {
			errs = append(errs, err)
		}
	}
	if w.Open == nil {
		for _, p := range s.Apps {
			if slices.Contains([]pack.Job{pack.MediaServer, pack.RequestManager, pack.MusicServer}, p.Job) {
				s.open = append(s.open, p.ID)
			}
		}
	} else {
		s.open = *w.Open
		for _, id := range s.open {
			if !slices.Contains(w.Apps, id) {
				wrong("open names %q, which isn't in apps", id)
			}
		}
	}
	if err := errors.Join(errs...); err != nil {
		return Stack{}, err
	}
	return s, nil
}

func startable(packs []pack.Pack) []string {
	var ids []string
	for _, p := range packs {
		if p.Starts() {
			ids = append(ids, p.ID)
		}
	}
	return ids
}

// missing says which apps can't work without another one that isn't in the stack.
func (s Stack) missing(packs []pack.Pack) []error {
	var errs []error
	if own := s.ownLibrary(); own != nil && len(s.doing(pack.DownloadClient)) > 1 && !s.savesToo() {
		errs = append(errs, fmt.Errorf("%s keeps your library in its own mount, where no other download client can put a film. So it has to be the only one", own.Name))
	}
	for _, p := range s.Apps {
		for _, n := range p.Needs {
			switch {
			case n.Network && len(s.doing(n.Job)) > 1:
				errs = append(errs, fmt.Errorf("%s can use only one VPN", p.Name))
			case n.Optional:
			case n.Job != "" && len(s.doing(n.Job)) == 0:
				var able []string
				for _, other := range packs {
					if other.Job == n.Job && other.Starts() {
						able = append(able, other.ID)
					}
				}
				errs = append(errs, fmt.Errorf("%s needs one of these apps: %s", p.Name, strings.Join(able, ", ")))
			case n.Job == pack.DownloadClient && !slices.ContainsFunc(s.clients(p), func(c pack.Pack) bool { return !slices.Contains(s.paused, c.ID) }):
				errs = append(errs, fmt.Errorf("%s needs a download client that takes new downloads", p.Name))
			case n.Folder == pack.Streams && !s.streams():
				errs = append(errs, fmt.Errorf("%s needs an app that provides a mount, and there is none in the list", p.Name))
			}
		}
	}
	return errs
}

// savesToo reports whether something goes in the ordinary library, next to the
// films and shows in an app's own mount. Only then is there work for another
// download client.
func (s Stack) savesToo() bool {
	own := slices.DeleteFunc(slices.Clone(s.Apps), func(p pack.Pack) bool { return p.Run.Library == nil })
	return len(own) == 1 && len(s.doing(pack.BookManager))+len(s.doing(pack.MusicManager))+len(s.doing(pack.AdultManager)) > 0
}

// clients returns the download clients that an app can use. Films and shows that
// belong in an app's own mount can only come from that app.
func (s Stack) clients(p pack.Pack) []pack.Pack {
	own := s.ownLibrary()
	return slices.DeleteFunc(s.doing(pack.DownloadClient), func(c pack.Pack) bool {
		return own != nil && c.ID != own.ID && (p.Job == pack.FilmManager || p.Job == pack.SeriesManager)
	})
}

// takesFrom reports whether p can use what peer downloads. An app that can't open a
// mount can't use one that streams. A client with the library in its own mount has
// no place there for the videos of an adult manager.
func (s Stack) takesFrom(p, peer pack.Pack) bool {
	if peer.Job != pack.DownloadClient {
		return true
	}
	if own := s.ownLibrary(); own != nil && own.ID == peer.ID && p.Job == pack.AdultManager {
		return false
	}
	return len(streaming([]pack.Pack{peer})) == 0 || slices.ContainsFunc(p.Needs, func(n pack.Need) bool { return n.Folder == pack.Streams })
}

// doing returns the apps that do a job.
func (s Stack) doing(job pack.Job) []pack.Pack {
	return slices.DeleteFunc(slices.Clone(s.Apps), func(p pack.Pack) bool { return p.Job != job })
}

// streams reports whether an app in the stack provides a mount with films.
func (s Stack) streams() bool {
	return slices.ContainsFunc(s.Apps, func(p pack.Pack) bool { return slices.Contains(p.Provides, pack.Streams) })
}
