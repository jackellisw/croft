// Package pack loads and checks the files that describe apps.
//
// The engine learns everything about an app from its pack. See docs/packs.md
// for the meaning of each field.
package pack

import (
	"cmp"
	"maps"
	"net/url"
	"slices"
	"strings"
)

// Format is the version of the pack format this program reads.
const Format = 1

// A Pack describes one app.
type Pack struct {
	Format int    `yaml:"format"`
	ID     string `yaml:"id"`
	Name   string `yaml:"name"`
	// What says in a few words what the app is for.
	What      string    `yaml:"what"`
	Job       Job       `yaml:"job"`
	Source    Source    `yaml:"source"`
	Recognise Recognise `yaml:"recognise"`
	// Run is nil when Croft can check the app but not start it yet.
	Run   *Run   `yaml:"run"`
	Needs []Need `yaml:"needs"`
	// Provides lists the shared folders that exist only while the app runs.
	Provides []string `yaml:"provides"`
	Offers   []string `yaml:"offers"`
	// API is nil when the app has nothing to ask.
	API    *API            `yaml:"api"`
	Calls  map[string]Call `yaml:"calls"`
	Checks []Check         `yaml:"checks"`
	Links  []Link          `yaml:"links"`
	// Follow has an entry for each kind that Croft can follow through the app.
	Follow []Follow `yaml:"follow"`
	// Playing is nil when Croft can't see what the app plays.
	Playing *Playing `yaml:"playing"`
	// Next is nil when Croft can't tell what somebody is likely to play next.
	Next *Next `yaml:"next"`
	// Keeps says how long the app keeps what was read from a film. Without it, a
	// second read is no faster than the first.
	Keeps []Keep `yaml:"keeps"`
	// Speed lists what decides how fast films start, skip and arrive.
	Speed []SpeedSetting `yaml:"speed"`
	// Connections is for an app that asks usenet providers itself.
	Connections *ProviderUse       `yaml:"connections"`
	Connect     map[string]Connect `yaml:"connect"`
	// Quality is for an app that gives others their quality profiles, and Profiles
	// says how to see which ones an app has.
	Quality  *Quality  `yaml:"quality"`
	Profiles *Profiles `yaml:"profiles"`
	First    []First   `yaml:"first"`
	// People is nil when Croft can't tell who uses the media server.
	People *People `yaml:"people"`
	// History is for an app that copies watch history from one media server to another.
	History *History `yaml:"history"`
	Backup  *Backup  `yaml:"backup"`
	// Moves is nil when Croft can't move the app out of a container with several apps.
	Moves    *Moves     `yaml:"moves"`
	Breaking []Breaking `yaml:"breaking"`
}

// A Job is the part an app plays between a request and playback.
type Job string

// The jobs an app can do.
const (
	RequestManager Job = "request-manager"
	SeriesManager  Job = "series-manager"
	FilmManager    Job = "film-manager"
	IndexerManager Job = "indexer-manager"
	DownloadClient Job = "download-client"
	VPN            Job = "vpn"
	StreamMount    Job = "stream-mount"
	MediaServer    Job = "media-server"
	// The rest are beside the chain. Films arrive and play without them, unless
	// an app in the chain keeps its data in the database.
	MusicManager Job = "music-manager"
	MusicServer  Job = "music-server"
	BookManager  Job = "book-manager"
	BookServer   Job = "book-server"
	Subtitles    Job = "subtitles"
	Statistics   Job = "statistics"
	ReverseProxy Job = "reverse-proxy"
	Database     Job = "database"
	// ChallengeSolver opens a website that wants proof of a real browser.
	ChallengeSolver Job = "challenge-solver"
	// Scraper finds releases itself, and an indexer manager searches it like a site.
	Scraper Job = "scraper"
	// OwnChain does everything from a wish to a film that plays, without the apps above.
	OwnChain Job = "own-chain"
	// Tunnel lets people in from the internet without an open port.
	Tunnel Job = "tunnel"
	// SignInPage asks who somebody is before a reverse proxy lets them through.
	SignInPage Job = "sign-in"
	// ProxyManager is a page to change the settings of a reverse proxy.
	ProxyManager Job = "proxy-manager"
	// DatabaseAdmin is a page to look inside a database.
	DatabaseAdmin Job = "database-admin"
	// AdultManager finds and sorts videos for adults.
	AdultManager Job = "adult-manager"
	// LibraryCleaner deletes films and shows by rules that a person made.
	LibraryCleaner Job = "library-cleaner"
	// Helper works for the other apps and not for a person. It looks after their
	// queue or settings, or copies what one of them knows to another.
	Helper Job = "helper"
)

// Jobs lists every job, from request to playback.
var Jobs = []Job{RequestManager, SeriesManager, FilmManager, IndexerManager, DownloadClient, VPN, StreamMount, MediaServer, MusicManager, MusicServer, BookManager, BookServer, Subtitles, Statistics, ReverseProxy, Database, ChallengeSolver, Scraper, OwnChain, Tunnel, SignInPage, ProxyManager, DatabaseAdmin, AdultManager, LibraryCleaner, Helper}

// A Source is how films arrive. A download client has one, and so has an app
// that mounts films which it gets itself, but that takes no downloads.
type Source string

// The sources.
const (
	UsenetStreamed   Source = "usenet-streamed"
	UsenetDownloaded Source = "usenet-downloaded"
	Debrid           Source = "debrid"
	Torrents         Source = "torrents"
)

// Sources lists every source, in the order people see them.
var Sources = []Source{UsenetStreamed, UsenetDownloaded, Debrid, Torrents}

// Streams reports whether films from the source play without a copy on this machine.
func (s Source) Streams() bool { return s == UsenetStreamed || s == Debrid }

// A Group is where people look for an app.
type Group string

// The groups.
const (
	Watch    Group = "Watch"
	Request  Group = "Request"
	Find     Group = "Find"
	Download Group = "Download"
	Stream   Group = "Stream"
	Music    Group = "Music"
	Books    Group = "Books"
	Network  Group = "Network"
	Extras   Group = "Extras"
)

// Groups lists them in the order people see them.
var Groups = []Group{Watch, Request, Find, Download, Stream, Music, Books, Network, Extras}

// Group returns the group of the app. It follows from the app's job.
func (p Pack) Group() Group {
	switch p.Job {
	case MediaServer:
		return Watch
	case RequestManager:
		return Request
	case SeriesManager, FilmManager, IndexerManager, Scraper, AdultManager:
		return Find
	case DownloadClient:
		if p.Source.Streams() {
			return Stream
		}
		return Download
	case StreamMount, OwnChain:
		return Stream
	case MusicManager, MusicServer:
		return Music
	case BookManager, BookServer:
		return Books
	case VPN, ReverseProxy, Tunnel, SignInPage, ProxyManager:
		return Network
	default:
		return Extras
	}
}

// Page is the name of the port that has the app's own page.
const Page = "web"

// Recognise says how to spot the app in a stack that already exists.
type Recognise struct {
	// Images are patterns for the image name without its registry or tag.
	Images []string `yaml:"images"`
	// VersionEnv is the variable that holds the version, for images without a version label.
	VersionEnv string `yaml:"version_env"`
	// Command is a word the container's command must contain, for images that do several jobs.
	Command string `yaml:"command"`
	// Moved is for images that keep the app's own folders in other places than Run says.
	Moved *Moved `yaml:"moved"`
}

// Moved says which images keep which folders elsewhere. Images are patterns as in
// Recognise, and Folders has names from Run.
type Moved struct {
	Images  []string          `yaml:"images"`
	Folders map[string]string `yaml:"folders"`
}

// MovedTo returns the pack for an image that keeps these folders elsewhere. The
// pack itself stays as it is.
func (p Pack) MovedTo(folders map[string]string) Pack {
	move := func(file string) string {
		for name, to := range folders {
			if from := p.Run.Folders[name]; file == from || strings.HasPrefix(file, from+"/") {
				return to + strings.TrimPrefix(file, from)
			}
		}
		return file
	}
	all := func(files []string) []string {
		files = slices.Clone(files)
		for i := range files {
			files[i] = move(files[i])
		}
		return files
	}
	sources := func(places []KeySource) []KeySource {
		places = slices.Clone(places)
		for i := range places {
			places[i].File = move(places[i].File)
		}
		return places
	}
	run := *p.Run
	run.Folders = maps.Clone(run.Folders)
	maps.Copy(run.Folders, folders)
	if p.API != nil {
		api := *p.API
		api.Key, api.KeyForApps, api.PortIn = sources(api.Key), sources(api.KeyForApps), sources(api.PortIn)
		p.API = &api
	}
	p.Links = slices.Clone(p.Links)
	for i, l := range p.Links {
		if l.Settings != nil {
			p.Links[i].Settings = &Settings{Host: sources(l.Settings.Host), Port: sources(l.Settings.Port), UsualPort: l.Settings.UsualPort, Hidden: sources(l.Settings.Hidden)}
		}
	}
	if p.Backup != nil {
		p.Backup = &Backup{Include: all(p.Backup.Include), Skip: all(p.Backup.Skip)}
	}
	p.Run = &run
	return p
}

// Run says how to start the app in a stack Croft creates. Without an image,
// Croft can only check the app, and Run says what its container is like.
type Run struct {
	Image   string `yaml:"image"`
	Version string `yaml:"version"`
	Digest  string `yaml:"digest"`
	// SignIn is for an image that not everybody can have.
	SignIn  *SignIn  `yaml:"sign_in"`
	UserEnv []string `yaml:"user_env"`
	// Env are variables with a fixed value. It can have the placeholders of a File, except a new key.
	Env     map[string]string `yaml:"env"`
	Ports   map[string]int    `yaml:"ports"`
	Folders map[string]string `yaml:"folders"`
	// Command takes the place of the image's own arguments.
	Command []string `yaml:"command"`
	// Library is for a download client whose films must stay in its own mount.
	Library *OwnLibrary `yaml:"library"`
	// Also is for a download client that can do a second app's work.
	Also *Also `yaml:"also"`
	// PortEnv is the variable that moves the API's port inside the container.
	// It is for apps that refuse a call to any other port than their own.
	PortEnv string `yaml:"port_env"`
	// AnyUser means that Docker can run the image as any user.
	AnyUser bool `yaml:"any_user"`
	// Details asks for what only the user knows, such as the login for a VPN.
	// The user puts it in a file of variables.
	Details string `yaml:"details"`
	// Takes is a file that the user can hand over on the page instead.
	Takes *Takes `yaml:"takes"`
	// Owner is for an app that belongs to an account at its maker.
	Owner *Owner `yaml:"owner"`
	// Shortcut is a page of the app with something that Croft chose, and that a person
	// may want to change.
	Shortcut *Shortcut `yaml:"shortcut"`
	// Choice is what a person reads when they choose between apps for a new stack.
	Choice *Choice `yaml:"choice"`
	// Makes lists folders inside the shared folders that the app expects.
	Makes []string `yaml:"makes"`
	// Gives are files that the app can't start its work without, and that Croft
	// downloads. It leaves one that is there.
	Gives []Given `yaml:"gives"`
	// Ready is for an app that needs long after its first start before another app
	// can use it, if no check says so.
	Ready *Ready `yaml:"ready"`
	// Files are the first settings of a new app.
	Files []File `yaml:"files"`
	// EnvFile is the path of the one in Files that holds variables. It is for an
	// app that takes a password only from those, so that no plan has to show it.
	EnvFile string `yaml:"env_file"`
	// Finish is what the user has to do in the app after its first start.
	// {page} is the address of its page.
	Finish string `yaml:"finish"`
	// Languages has the app's own codes for {language}, where they aren't the usual ones.
	Languages map[string]string `yaml:"languages"`
	// Accounts are what a person can type on the page, for Croft to put in the app.
	Accounts []Account `yaml:"accounts"`
	// Asks are what only this app needs to know, in the text of its Files.
	Asks []Question `yaml:"asks"`
	// Left takes the place of Finish if the person typed all of them.
	Left string `yaml:"left"`
	// Permissions are what the app needs beyond an ordinary container.
	Permissions *Permissions `yaml:"permissions"`
}

// An OwnLibrary has the folders in an app's mount where the apps that use it keep
// their films and shows. They are there only once the app is ready. A film that
// goes elsewhere would come over the network as a whole, and fill the disk.
type OwnLibrary struct {
	Films string `yaml:"films"`
	TV    string `yaml:"tv"`
}

// Ready says how to see that a new app has what the others need from it. Until
// ends the sentence "Wait for the app to".
type Ready struct {
	Call string `yaml:"call"`
	// Each and Only pick the entries in the answer that have to pass Must. Without
	// Each, the whole answer has to. An app without such an entry isn't ready.
	Each  string `yaml:"each"`
	Only  []Test `yaml:"only"`
	Must  *Test  `yaml:"must"`
	Until string `yaml:"until"`
	// Start are the calls that make the app look now for what the others need from
	// it, if it would otherwise take its time. {key} in a path is the app's own key.
	Start []string `yaml:"start"`
}

// Slow returns the call that shows whether the app is ready for the others, and
// what it does until then. Both are empty for an app that nothing waits for.
func (p Pack) Slow() (call, until string) {
	if p.Run != nil && p.Run.Ready != nil {
		return p.Run.Ready.Call, p.Run.Ready.Until
	}
	for _, k := range p.Checks {
		if k.Loading != nil && k.Loading.Until != "" {
			return k.Call, k.Loading.Until
		}
	}
	return "", ""
}

// Also says how a download client takes usenet too, once somebody has a provider
// for it. The other apps then have it as two download clients, with one key.
type Also struct {
	// Source is how films from usenet arrive through it.
	Source Source `yaml:"source"`
	// Name is what the other apps call the second client, and Offers which API
	// that one copies.
	Name   string   `yaml:"name"`
	Offers []string `yaml:"offers"`
	// Text goes at the end of the app's one settings file. It has the main
	// provider, and {backups} is a list with the text of Backup for each other one.
	Text   string `yaml:"text"`
	Backup string `yaml:"backup"`
}

// A SignIn says what a person needs to download the image. The registry is in
// the image's name. The other fields are words for the person.
type SignIn struct {
	// Name is what to call the sign-in, and Say where to get access to the image.
	Name string `yaml:"name"`
	Say  string `yaml:"say"`
	// User and Token are the names of the two things to type. Note says which
	// kind of token it has to be, and what else that token can do.
	User  string `yaml:"user"`
	Token string `yaml:"token"`
	Note  string `yaml:"note"`
	// Ended is why a registry can refuse a sign-in that worked before, such as
	// "your subscription has ended".
	Ended string `yaml:"ended"`
}

// Starts reports whether Croft can start the app, and not only check it.
func (p Pack) Starts() bool { return p.Run != nil && p.Run.Image != "" }

// An Ask is an account that a person has, or makes up. Several apps can use the same one.
type Ask string

// The accounts that Croft asks for. A call can use what was typed as {login.name},
// {usenet-provider.host} and so on.
const (
	Login          Ask = "login"           // name, password
	UsenetProvider Ask = "usenet-provider" // host, port, encrypted, name, password, connections, priority, title, id
	UsenetIndexer  Ask = "usenet-indexer"  // address, host, key, title
	// ScraperSite is a scraper that somebody else runs, for people with a key.
	ScraperSite Ask = "scraper" // address, host, key, title
)

// Asks lists all of them.
var Asks = []Ask{Login, UsenetProvider, UsenetIndexer, ScraperSite}

// A Question asks a person for one account. Several apps can use the answer, or
// it is in the Asks of the one app that needs it.
type Question struct {
	Ask Ask `yaml:"ask"`
	// Name is the title of the question, and What names the account in a sentence.
	Name string `yaml:"name"`
	What string `yaml:"what"`
	Say  string `yaml:"say"`
	// Optional means that the app also works without it.
	Optional bool    `yaml:"optional"`
	Fields   []Field `yaml:"fields"`
	// Many means that a person can have several. No pack can ask for that.
	Many bool `yaml:"-"`
}

// A Field is one thing to type.
type Field struct {
	ID   string `yaml:"id"`
	Name string `yaml:"name"`
	Note string `yaml:"note"`
	// Secret fields never get into a plan.
	Secret bool `yaml:"secret"`
	// Usual is there before the person types anything.
	Usual string `yaml:"usual"`
	// Options are the only answers, if there are any.
	Options []Option `yaml:"options"`
	// Optional fields can stay empty.
	Optional bool `yaml:"optional"`
}

// An Option is one answer to choose.
type Option struct {
	ID   string `yaml:"id"`
	Name string `yaml:"name"`
}

// An Account says how to put what a person typed in the app. Croft leaves the
// app as it is if there is an entry that passes the tests in Same. Without
// Same, any entry will do.
type Account struct {
	Ask  Ask    `yaml:"ask"`
	Call string `yaml:"call"`
	List string `yaml:"list"`
	Each string `yaml:"each"`
	Same []Test `yaml:"same"`
	// Try tests the account first. It must not change anything.
	Try *Try `yaml:"try"`
	// Undo takes the account out again. Ours picks out an entry that Croft made,
	// because Croft removes no other.
	Undo string `yaml:"undo"`
	Ours []Test `yaml:"ours"`
	// Session is for the first login of a new app. Before and Then are what the app
	// wants before and after Call, until it counts as set up.
	Session *Session `yaml:"session"`
	Before  []string `yaml:"before"`
	Then    []string `yaml:"then"`
	// Key is for an app whose key Croft can't read. It makes one with the login.
	Key *NewKey `yaml:"key"`
	// Through is an API that another app offers, if that one knows the login. The
	// calls can then have the placeholders of a peer. Without such an app in the
	// stack, Croft doesn't make the login.
	Through string `yaml:"through"`
	// Taken is the HTTP status of Call if the app has a login already, for one
	// without a session. List can be missing for an app that says it only in this way.
	Taken int `yaml:"taken"`
	// Now is what the entry passes once it has the person's login, if Same can't tell.
	Now []Test `yaml:"now"`
	// NewKey means that the app makes itself another key when it gets this login. No
	// other app gets the key before that.
	NewKey bool `yaml:"new_key"`
	// Finish is what the person does without this account, if that isn't in the
	// app's own Finish. Its placeholders are the same.
	Finish string `yaml:"finish"`
	// Refuses is how Croft makes sure of a login before other devices can open the app.
	Refuses *Refuses `yaml:"refuses"`
	// Code is where a new app keeps the code that it asks for before it takes a
	// login. Croft reads it like a key, and fills it in for {setup.code}.
	Code *KeySource `yaml:"code"`
	// Opens means that nobody gets into the app before it has this login, because
	// it makes its key at the same moment. A session always means that.
	Opens bool `yaml:"opens"`
}

// Refuses is a call that Croft makes as a stranger, without a key. An app that has
// a login answers with 401 or 403, or sends the caller to the page at To.
type Refuses struct {
	Call string `yaml:"call"`
	To   string `yaml:"to"`
}

// A Try is a call whose answer has something at Wrong if the account doesn't
// work. If an app always has something there, Must says when the account works.
type Try struct {
	Call  string `yaml:"call"`
	Wrong string `yaml:"wrong"`
	Must  *Test  `yaml:"must"`
}

// A File is a settings file for an app that has never run. Text can have
// placeholders. {library} and {downloads} are the shared folders, {self.host}
// is the app's name on the network, and {random 32} is a new key of 32
// characters. {random 32 apps} is the same key wherever it stands.
type File struct {
	Path string `yaml:"path"`
	Text string `yaml:"text"`
}

// A Given is a file from the internet. Path is below the shared folders, From is
// an address whose file never changes, and SHA256 is what the file must be.
type Given struct {
	Path   string `yaml:"path"`
	What   string `yaml:"what"`
	From   string `yaml:"from"`
	SHA256 string `yaml:"sha256"`
}

// A Choice helps a person choose the app for a job. Usual marks the one that
// Croft suggests.
type Choice struct {
	Short string `yaml:"short"`
	Say   string `yaml:"say"`
	Usual bool   `yaml:"usual"`
	// OnlyFilms means that the app is no use to somebody who wants no films or shows.
	OnlyFilms bool `yaml:"only_films"`
	// Try is what a person reads before they try the app next to the one they have.
	Try *TryWords `yaml:"try"`
}

// TryWords are a few words each. Logins says how people get in, and Paid what
// costs extra, if anything.
type TryWords struct {
	Line   string `yaml:"line"`
	Logins string `yaml:"logins"`
	Paid   string `yaml:"paid"`
}

// WireGuard and Code are the formats of what a person hands over.
const (
	WireGuard = "wireguard"
	Code      = "code"
)

// Takes is something that only the user can get. Croft checks it, and writes it
// where the app looks for it. It is a file that holds everything in Details, such
// as the one that a VPN provider offers, or a code for the app's first start.
type Takes struct {
	// Name is what the user knows it by, Say where to get it, and File what to call the file.
	Name   string `yaml:"name"`
	Say    string `yaml:"say"`
	File   string `yaml:"file"`
	Format string `yaml:"format"`
	// Pattern is what a code looks like, Link where to get one, and Late what to
	// say if the app has no key after its first start, because the code was too old.
	Pattern string `yaml:"pattern"`
	Link    string `yaml:"link"`
	Late    string `yaml:"late"`
	// Path is where the app reads it, and Env the variables that go with it.
	Path string            `yaml:"path"`
	Env  map[string]string `yaml:"env"`
}

// Permissions let a container do more than usual. Why tells the user the reason.
type Permissions struct {
	Capabilities []string `yaml:"capabilities"`
	Devices      []string `yaml:"devices"`
	// Security are options such as "apparmor:unconfined".
	Security []string `yaml:"security"`
	Why      string   `yaml:"why"`
}

// A Need is one thing the app uses. Exactly one of Job and Folder is set.
type Need struct {
	Job    Job    `yaml:"job"`
	Folder string `yaml:"folder"`
	Access Access `yaml:"access"`
	// Part is a folder inside the shared one, for an app that gets only that, and
	// At is the place where it wants it.
	Part string `yaml:"part"`
	At   string `yaml:"at"`
	// Where says how to ask the app where it has the folder.
	Where *Where `yaml:"where"`
	Many  bool   `yaml:"many"`
	// Network means the app's traffic goes through the app that does Job.
	Network  bool   `yaml:"network"`
	Optional bool   `yaml:"optional"`
	Why      string `yaml:"why"`
}

// Where finds folders in the answer to a call. Each and Paths work as in a Check.
type Where struct {
	Call  string `yaml:"call"`
	Each  string `yaml:"each"`
	Paths string `yaml:"paths"`
}

// The shared folders.
const (
	Library   = "library"
	Downloads = "downloads"
	// Streams holds mounts with films that aren't on this machine.
	Streams = "streams"
)

// WhereIs returns how to find a shared folder, or nil if the pack doesn't say.
func (p Pack) WhereIs(folder string) *Where {
	for _, n := range p.Needs {
		if n.Folder == folder {
			return n.Where
		}
	}
	return nil
}

// ThroughVPN is the name of the result about whether the app uses a VPN's network.
const ThroughVPN = "through-vpn"

// VPNNeed returns what the pack says about a VPN, or nil if it says nothing.
func (p Pack) VPNNeed() *Need {
	for i, n := range p.Needs {
		if n.Network {
			return &p.Needs[i]
		}
	}
	return nil
}

// Access is what an app does with a folder.
type Access string

// The kinds of folder access.
const (
	Read  Access = "read"
	Write Access = "write"
)

// API says how to reach the app and log in to it. Without a header, Croft calls
// it without a key, and the key is only for other apps.
type API struct {
	Port   string `yaml:"port"`
	Header string `yaml:"header"`
	Value  string `yaml:"value"`
	// Param is for an app that takes its key as a part of the address, and not in
	// a header. Croft sends it only when it changes the app.
	Param string      `yaml:"param"`
	Key   []KeySource `yaml:"key"`
	// KeyForApps is where to read the key that other apps send to this one, if
	// it isn't Key.
	KeyForApps []KeySource `yaml:"key_for_apps"`
	// Ask is the question for the user when no key source works.
	Ask string `yaml:"ask"`
	// PortIn lists places that can hold another port than the usual one.
	PortIn []KeySource `yaml:"port_in"`
	// Optional means that the app can run with its API switched off. Then no
	// answer says nothing about the app, and Ask says how to switch it on.
	Optional bool `yaml:"optional"`
	// Names is for an app that answers only to the names on a list of its own.
	Names *Names `yaml:"names"`
}

// KeyedCall returns a small call that the app answers only with the right key.
// It is the first one among the checks and the links that needs a key.
func (p Pack) KeyedCall() (Call, bool) {
	if p.API == nil || p.API.Header == "" {
		return Call{}, false
	}
	var names []string
	for _, k := range p.Checks {
		names = append(names, k.Call)
	}
	for _, l := range p.Links {
		names = append(names, l.Call)
	}
	for _, name := range names {
		if c, ok := p.Calls[name]; ok && c.Get != "" && c.Effect == None && !c.Open && !c.ReadsMedia && !strings.Contains(c.Get, "{") {
			return c, true
		}
	}
	return Call{}, false
}

// Names says how an app treats the name that it is called by.
type Names struct {
	// Use is a name that is always on the list. Without it, the app accepts any
	// address made of numbers, and Croft uses that.
	Use string `yaml:"use"`
	// Refused is the HTTP status for any other name.
	Refused int `yaml:"refused"`
	// Allow tells the user how to put {name} on the list.
	Allow string `yaml:"allow"`
}

// A KeySource is one place to read the app's key, or its port. Exactly one of File and Env is set.
// In XML, "/@Name" at the end of At is an attribute. In "env", which is a file of
// NAME=value lines, At is the name.
//
// Only a Setting, or a place for a port, can have a Flag. Alone, it is an argument of the container, such
// as "cache-mode" for "--cache-mode full". With File, it is one in the text at At.
type KeySource struct {
	File   string            `yaml:"file"`
	Format string            `yaml:"format"`
	Table  string            `yaml:"table"`
	Where  map[string]string `yaml:"where"`
	At     string            `yaml:"at"`
	// Inside is a path in the JSON that a database holds at At.
	Inside string `yaml:"inside"`
	Env    string `yaml:"env"`
	Flag   string `yaml:"flag"`
}

// SetupCode returns where p keeps the code for its first login. It is nil for
// an app that asks for none.
func (p Pack) SetupCode() *KeySource {
	if p.Run == nil {
		return nil
	}
	for _, a := range p.Run.Accounts {
		if a.Code != nil {
			return a.Code
		}
	}
	return nil
}

// Effect is what a call does to the app.
type Effect string

// The effects a call can have.
const (
	// None changes nothing.
	None Effect = "none"
	// Refresh makes the app look at itself again. It needs a person to ask for a check.
	Refresh Effect = "refresh"
	// Change alters the app. It needs an approved plan.
	Change Effect = "change"
)

// A Call is one request Croft may make. Croft makes no request that a pack doesn't list.
// Exactly one of Get, Post, Put and Delete is set.
type Call struct {
	Get    string            `yaml:"get"`
	Post   string            `yaml:"post"`
	Put    string            `yaml:"put"`
	Patch  string            `yaml:"patch"`
	Delete string            `yaml:"delete"`
	Query  map[string]string `yaml:"query"`
	// Body is what to send. A put for a login sends all that the account's List
	// gave, with only these fields changed.
	Body map[string]any `yaml:"body"`
	// Items take the place of Body for an app that wants a list.
	Items []any `yaml:"items"`
	// Form sends the body as a web form, for an app that doesn't take JSON.
	// An object in it goes as JSON.
	Form bool `yaml:"form"`
	// Page marks a call that the page of an app built with SvelteKit makes itself,
	// for an app whose API can't do it. A get reads what the page shows, and a post
	// sends one of its forms.
	Page bool `yaml:"page"`
	// Sheet is a page of the app with a form that this call sends back, for an app
	// without an API. Only the fields in Body change. See internal/engine/sheet.go.
	Sheet string `yaml:"sheet"`
	// Headers go with the call, for an app that wants what somebody typed there.
	Headers map[string]string `yaml:"headers"`
	// Basic signs in for this one call.
	Basic  *Basic `yaml:"basic"`
	Effect Effect `yaml:"effect"`
	Why    string `yaml:"why"`
	// Open marks a call that the app answers without a key.
	Open bool `yaml:"open"`
	// Text marks an answer that is plain text instead of JSON.
	Text bool `yaml:"text"`
	// Redirect marks a call that the app answers by sending the caller to another
	// page. The answer is the path of that page, and Croft doesn't go there.
	Redirect bool `yaml:"redirect"`
	// Faults are HTTP statuses that come with a proper answer, for an app that
	// uses them to say what is wrong with it.
	Faults []int `yaml:"faults"`
	// Blank means that the app can answer with the HTTP status 204 and no words,
	// and that this is a proper answer with nothing in it.
	Blank bool `yaml:"blank"`
	// None is what the answer looks like when there is nothing to list, for an
	// app that then leaves the list out.
	None *Test `yaml:"none"`
	// Done says how to see that a call with the effect refresh has finished.
	Done *Done `yaml:"done"`
	// ReadsMedia marks a call that may fetch data from a paid provider.
	ReadsMedia bool `yaml:"reads_media"`
}

// Basic is a name and a password that go with a call, as in RFC 7617.
type Basic struct {
	Name     string `yaml:"name" json:"name"`
	Password string `yaml:"password" json:"password"`
}

// Address is the path of the call, with its query.
func (c Call) Address() string {
	path := c.Get + c.Post + c.Put + c.Patch + c.Delete // Only one of them is set.
	if len(c.Query) == 0 {
		return path
	}
	query := url.Values{}
	for name, value := range c.Query {
		query.Set(name, value)
	}
	return path + "?" + query.Encode()
}

// Done is a call that tells how far the app is. The answer to the first call
// fills its placeholders. Croft asks until Must is true.
type Done struct {
	Call string `yaml:"call"`
	Must *Test  `yaml:"must"`
}

// Status is the result of a check.
type Status string

// The statuses a pack can name. The engine also uses "blocked".
const (
	OK      Status = "ok"
	Broken  Status = "broken"
	Unknown Status = "unknown"
	Skipped Status = "skipped"
)

// A Check is one question about the app. It has Must, Paths, both of them, Read or Listens.
type Check struct {
	ID string `yaml:"id"`
	// After names earlier checks. If one of them is broken, this check is blocked.
	After   []string `yaml:"after"`
	Call    string   `yaml:"call"`
	Refresh string   `yaml:"refresh"`
	// Variables takes the place of Call, for what an app shows only in the
	// variables of its container. The items are the ones that are set, each with a
	// name and a value. A value can be a secret, so no sentence can have it.
	Variables []string `yaml:"variables"`
	// Each finds the list to look at. "." is the whole answer.
	Each string `yaml:"each"`
	// Only picks the items to look at. Without Each, the answer itself is the only one.
	Only []Test `yaml:"only"`
	// Then is a second call, which Croft makes once for each item that is left. The
	// item fills its placeholders, and gets the answer as "answer".
	Then string `yaml:"then"`
	// Enough is "one" when a single passing item is enough.
	Enough string `yaml:"enough"`
	Must   *Test  `yaml:"must"`
	// Listens is for an app that doesn't speak HTTP. Croft opens a connection to
	// it and sends nothing. If the container has a health test, that counts too.
	Listens bool `yaml:"listens"`
	// Healthy means that the health test Docker runs in the container must pass
	// too. It goes with Must.
	Healthy bool `yaml:"healthy"`
	// Down means that the app is no use while this check is broken.
	Down bool `yaml:"down"`
	// Paths finds the folders that a check is about. Without Must, the app's
	// container must be able to see them.
	Paths string `yaml:"paths"`
	// Access is "write" when the app must be able to save files in Paths.
	Access Access `yaml:"access"`
	// Read names the call that reads part of a real file.
	Read string `yaml:"read"`
	// File finds the file's path, as the app's container sees it. It goes with Read.
	File   string `yaml:"file"`
	Empty  *Empty `yaml:"empty"`
	OK     string `yaml:"ok"`
	Broken string `yaml:"broken"`
	// Note says more about items that pass but are worth knowing about.
	Note *Note `yaml:"note"`
	// Loading is for an app that runs, and isn't ready yet.
	Loading *Loading `yaml:"loading"`
	// Refused is for an app that shows this only to a person who is signed in.
	Refused *Refused `yaml:"refused"`
	// Topic is what the check is about, if that doesn't follow from the rest.
	Topic Topic `yaml:"topic"`
	// Short takes the place of sentences that are too long for a title.
	Short Short `yaml:"short"`
}

// Loading says how to see that an app is still busy with its start. That is no
// fault, and a restart would only make it begin again. Until it is over, Croft
// looks at nothing that comes from the app, and touches none of it. Status is an
// HTTP status, and When a test on the answer. One of them is set.
type Loading struct {
	Status int    `yaml:"status"`
	When   *Test  `yaml:"when"`
	Say    string `yaml:"say"`
	Short  string `yaml:"short"`
	// Until ends the sentence "Wait for the app to". A new stack waits for that
	// before it does what needs the app.
	Until string `yaml:"until"`
}

// Refused says what it means that an app without a key for Croft wants a login.
// That is no fault. Croft can't tell, and Say tells the person why.
type Refused struct {
	Say   string `yaml:"say"`
	Short string `yaml:"short"`
}

// A Note is a sentence for each item that Only picks out.
type Note struct {
	Only []Test `yaml:"only"`
	Say  string `yaml:"say"`
	// Minor means that the notes are small things, such as a newer version. They
	// don't make the app look as if it needs a person.
	Minor bool `yaml:"minor"`
}

// Short holds shorter sentences, with the app's name in them. Any can be empty.
type Short struct {
	OK     string `yaml:"ok"`
	Broken string `yaml:"broken"`
	// Empty goes with the sentence in Empty.
	Empty string `yaml:"empty"`
	// Note is for a check that passes, but has notes.
	Note string `yaml:"note"`
}

// A Topic is what a check is about.
type Topic string

// The topics.
const (
	Running     Topic = "running"
	Connections Topic = "connections"
	Storage     Topic = "storage"
	Accounts    Topic = "accounts"
	Playback    Topic = "playback"
	Reports     Topic = "reports"
)

// Topics lists them in the order people see them.
var Topics = []Topic{Running, Connections, Storage, Accounts, Playback, Reports}

// TopicOf returns what one of the pack's checks is about. A check that waits for
// a link or a folder is about that. The rest is what the app says about itself.
func (p Pack) TopicOf(k Check) Topic {
	link := func(id string) bool {
		return id == ThroughVPN || slices.ContainsFunc(p.Links, func(l Link) bool { return l.ReachID() == id })
	}
	folder := func(id string) bool {
		return slices.ContainsFunc(p.Checks, func(earlier Check) bool { return earlier.ID == id && earlier.Paths != "" })
	}
	switch {
	case k.Topic != "":
		return k.Topic
	case k.Read != "":
		return Playback
	case k.Paths != "" || slices.ContainsFunc(k.After, folder):
		return Storage
	case len(k.After) == 0:
		return Running
	case slices.ContainsFunc(k.After, link):
		return Connections
	default:
		return Reports
	}
}

// A Test looks at one value. Exactly one of Is, In, NotIn, Exists, Future and
// WithinHours is set. A value that is missing makes the check unknown, unless the
// test is one of the last three. Future passes for a date that hasn't come yet,
// and WithinHours for one that is at most that many hours ago.
type Test struct {
	At     string `yaml:"at"`
	Is     any    `yaml:"is"`
	In     []any  `yaml:"in"`
	NotIn  []any  `yaml:"not_in"`
	Exists bool   `yaml:"exists"`
	// Plans hold tests, and a plan's ID comes from its text. So it is there only when set.
	Future      bool `yaml:"future" json:",omitempty"`
	WithinHours int  `yaml:"within_hours" json:",omitempty"`
}

// Empty is the result when a list has nothing to look at.
type Empty struct {
	Status Status `yaml:"status"`
	Say    string `yaml:"say"`
}

// A Link says how to read the connections the app already has. It has either
// Host and Port, or URL, or Settings.
type Link struct {
	Job Job `yaml:"job"`
	// As tells this link from another one with the same job.
	As string `yaml:"as"`
	// Settings finds the database that the app keeps its data in.
	Settings *Settings `yaml:"settings"`
	Call     string    `yaml:"call"`
	Each     string    `yaml:"each"`
	Only     []Test    `yaml:"only"`
	// Unless skips an entry when it passes all of these tests.
	Unless []Test `yaml:"unless"`
	Name   string `yaml:"name"`
	Host   string `yaml:"host"`
	Port   string `yaml:"port"`
	URL    string `yaml:"url"`
	// Key finds the key that the app holds for the other one.
	Key string `yaml:"key"`
	// Save says how to change an entry. Without it, only the user can.
	Save *Save `yaml:"save"`
	// Hold says how the app keeps an entry and gives it nothing new to do. NoHold
	// is for an app that has no way to do that. The plan then says so.
	Hold   *Hold `yaml:"hold"`
	NoHold bool  `yaml:"no_hold"`
	// Elsewhere is true when an entry can rightly lead away from this machine.
	Elsewhere bool `yaml:"elsewhere"`
}

// Settings says where the app's own settings name its database. Croft can't ask
// the app, because it doesn't answer without one. No host means no database.
type Settings struct {
	Host []KeySource `yaml:"host"`
	Port []KeySource `yaml:"port"`
	// UsualPort is the port that the app uses if its settings name none.
	UsualPort int `yaml:"usual_port"`
	// Hidden lists places that also mean a database, but hold a login in the same
	// value. Croft looks only whether there is anything, and can't tell where the
	// database is.
	Hidden []KeySource `yaml:"hidden"`
}

// A Save replaces one entry with a changed copy of itself.
type Save struct {
	Call string `yaml:"call"`
	// Without names fields that the app returns but doesn't take back.
	Without []string `yaml:"without"`
}

// A Hold is a tag that no film has. An entry with that tag gets nothing new,
// and the app still takes in what it has. The call makes the tag.
type Hold struct {
	First `yaml:",inline"`
	// At is where an entry lists its tags, and ID what a tag is called there.
	At string `yaml:"at"`
	ID string `yaml:"id"`
}

// Playing says how to see what the app plays right now, and whether each device
// gets the file as it is. It never names the person who watches, or an address.
type Playing struct {
	Call string `yaml:"call"`
	Each string `yaml:"each"`
	Only []Test `yaml:"only"`
	// Device lists places for the name of the device. The first one with a text wins.
	Device []string `yaml:"device"`
	// Title lists sentences. The first one that has all its values wins.
	Title []string `yaml:"title"`
	// Converted is true if one of its tests passes, and Direct if all of them do.
	// Converted comes first. If neither is true, Croft can't tell.
	Converted []Test `yaml:"converted"`
	Direct    []Test `yaml:"direct"`
	Why       []Why  `yaml:"why"`
}

// A Why finds the app's reasons for converting a file. Words puts each one in
// plain words, or in none if it isn't a reason. A reason that isn't in Words is
// shown as the app gives it.
type Why struct {
	At    string            `yaml:"at"`
	Words map[string]string `yaml:"words"`
}

// Next says how to find what somebody is likely to play next. It needs Playing.
// ID, User, Series, At and Length are places in an entry of what plays. The calls
// can use the first three as {id}, {user} and {series}. Croft forgets the user as
// soon as the film has stopped.
type Next struct {
	ID     string `yaml:"id"`
	User   string `yaml:"user"`
	Series string `yaml:"series"`
	At     string `yaml:"at"`
	Length string `yaml:"length"`
	// Second is how many units of At and Length are one second.
	Second int64 `yaml:"second"`
	// Each is where all the calls below have their list, and Item how to read an entry.
	Each string   `yaml:"each"`
	Item NextItem `yaml:"item"`
	// One finds a film or an episode by its {id}, and Stopped also says where
	// somebody left it. After lists the episodes of a {series} in order, or the
	// ones from {id} on. New lists what came last, with the newest first, and Of
	// finds a {series}, with the numbers that Follow knows.
	One     string `yaml:"one"`
	Stopped string `yaml:"stopped"`
	After   string `yaml:"after"`
	New     string `yaml:"new"`
	Of      string `yaml:"of"`
	// Read is the call that reads the film. An entry fills its placeholders.
	Read string `yaml:"read"`
}

// A NextItem has places in an entry that is a film or an episode. Only an
// episode has something at Series.
type NextItem struct {
	ID   string `yaml:"id"`
	File string `yaml:"file"`
	// Title lists sentences. The first one that has all its values wins.
	Title   []string `yaml:"title"`
	Stopped string   `yaml:"stopped"`
	Series  string   `yaml:"series"`
	Season  string   `yaml:"season"`
	Episode string   `yaml:"episode"`
}

// A Keep says how long something that was read from a film stays at hand. It
// holds if all of Set and Only fit. The first one that holds wins.
type Keep struct {
	// Set are settings of the app that Croft reads without asking it.
	Set []Setting `yaml:"set"`
	// Call asks the app about its settings, and Only tests the answer.
	Call string `yaml:"call"`
	Only []Test `yaml:"only"`
	// For is how long, such as "1h". Without it, there is no such limit.
	For *Setting `yaml:"for"`
	// Fleeting means that a film that plays can push it out.
	Fleeting bool `yaml:"fleeting"`
}

// Usual reports whether it holds if nobody changed a setting.
func (k Keep) Usual() bool {
	for _, s := range k.Set {
		if s.Usual != s.Is {
			return false
		}
	}
	return true
}

// Settings returns every setting that Keeps looks at.
func (p Pack) Settings() []Setting {
	var all []Setting
	for _, k := range p.Keeps {
		all = append(all, k.Set...)
		if k.For != nil {
			all = append(all, *k.For)
		}
	}
	return all
}

// A Setting is a value in the app's own settings, variables or arguments.
type Setting struct {
	In []KeySource `yaml:"in"`
	// At takes the place of In, for a value in the answer to the call. Unit goes
	// behind it.
	At   string `yaml:"at"`
	Unit string `yaml:"unit"`
	// Usual is what the app does if nobody set it. Without it, Croft can't tell.
	Usual string `yaml:"usual"`
	Is    string `yaml:"is"`
}

// ReachID is the name of the result that a link gives.
func (l Link) ReachID() string { return "reaches-" + cmp.Or(l.As, string(l.Job)) }

// A Kind is what somebody can ask for.
type Kind string

// The kinds.
const (
	TV   Kind = "tv"
	Film Kind = "film"
	// Album is music. People ask for it by the album.
	Album Kind = "music"
	Book  Kind = "book"
)

// Kinds lists them in the order people see them.
var Kinds = []Kind{TV, Film, Album, Book}

// One is the word for one item of the kind.
func (k Kind) One() string {
	switch k {
	case TV:
		return "show"
	case Album:
		return "album"
	default:
		return string(k)
	}
}

// Kind returns the only kind that the job is about. It is empty for a job that
// is about several, or about none.
func (j Job) Kind() Kind {
	switch j {
	case SeriesManager:
		return TV
	case FilmManager:
		return Film
	case MusicManager, MusicServer:
		return Album
	case BookManager, BookServer:
		return Book
	default:
		return ""
	}
}

// Stages lists the jobs that an item goes through, from the request to the app
// that shows it.
var Stages = [][]Job{
	{RequestManager},
	{SeriesManager, FilmManager, MusicManager, BookManager},
	{MediaServer, MusicServer, BookServer},
}

// Stage returns the job's place in Stages, or -1.
func (j Job) Stage() int {
	return slices.IndexFunc(Stages, func(jobs []Job) bool { return slices.Contains(jobs, j) })
}

// Finds reports whether an app with the job looks for what a person wants, and keeps it.
func (j Job) Finds() bool { return j.Stage() == 1 }

// Shows reports whether an app with the job plays or opens what a person wants.
func (j Job) Shows() bool { return j.Stage() == 2 }

// Follows returns how to follow an item of a kind through the app, or nil.
func (p Pack) Follows(kind Kind) *Follow {
	for i := range p.Follow {
		if p.Follow[i].Kind == kind {
			return &p.Follow[i]
		}
	}
	return nil
}

// A Follow says how to follow one item through the app, such as a film or a
// series. {item} in a sentence is its title and year, or one part of it.
// docs/packs.md has an example for each kind.
type Follow struct {
	// Kind is only for an app whose job is about several kinds. For the others
	// it follows from the job, and the loader fills it in.
	Kind Kind `yaml:"kind"`
	// Call lists items. {title} in its query is the title to look for.
	Call string `yaml:"call"`
	// All lists every item, for an app whose Call needs a title.
	All  string `yaml:"all"`
	Each string `yaml:"each"`
	// Only are tests that an item passes when somebody wants it, for an app that
	// also lists others. The Requests page leaves out an item that fails one,
	// unless it is here or on its way.
	Only []Test `yaml:"only"`
	// IDs finds the item's numbers in the catalogues that the apps share, by
	// the catalogue's name. Two apps mean the same item if one number is equal.
	IDs map[string]ID `yaml:"ids"`
	// Titles and Year find what the item is called. Year can also be a date.
	Titles []string `yaml:"titles"`
	Year   string   `yaml:"year"`
	// By finds who made the item, such as the artist. It tells two items with the
	// same title apart.
	By string `yaml:"by"`
	// About is for an app whose list has only numbers. Then Titles and Year are
	// in the answer to this call.
	About *About `yaml:"about"`
	// File finds the saved file, as the app's container sees it.
	File string `yaml:"file"`
	// Got is true for an item that is here, for an app that doesn't say where its file is.
	Got *Test `yaml:"got"`
	// Parts is for an item that isn't one file, such as a series.
	Parts *Parts `yaml:"parts"`
	// Added is when the item came into the app's list.
	Added string `yaml:"added"`
	// Queue is where the app says what it is downloading.
	Queue *Queue `yaml:"queue"`
	// Search is how a person can have the app look for a download again.
	Search *Search `yaml:"search"`
	// Stops say why an item gets no further. If the app says what is
	// here, they matter only while something is missing. The first one that fits wins.
	Stops []Stop `yaml:"stops"`
	// Has is the sentence for an item that got through this app.
	Has string `yaml:"has"`
	// Lacks is for an item that isn't in the list.
	Lacks Lacks `yaml:"lacks"`
}

// Listing returns the call that lists every item.
func (f Follow) Listing() string {
	if f.All != "" {
		return f.All
	}
	return f.Call
}

// An ID finds a number in an entry. Prefix is what stands before it, for an app
// that lists the numbers of several catalogues together.
type ID struct {
	At     string `yaml:"at"`
	Prefix string `yaml:"prefix"`
}

// Parts are what an item consists of, such as the episodes of a series.
type Parts struct {
	// One and Many are the words for them, such as "episode" and "episodes".
	One  string `yaml:"one"`
	Many string `yaml:"many"`
	// Wanted and Here find two counts in the item: the parts that should be here
	// by now, and the ones that are.
	Wanted string `yaml:"wanted"`
	Here   string `yaml:"here"`
	// While are tests of the item. If it fails one, the app looks for nothing,
	// so nothing is missing.
	While []Test `yaml:"while"`
	// List says how to name the parts. Without it, Croft only counts them.
	List *PartList `yaml:"list"`
}

// Word is what to call a number of parts.
func (p Parts) Word(count int) string {
	if count == 1 {
		return p.One
	}
	return p.Many
}

// A PartList finds the parts of one item. The placeholders in the call come from the item.
type PartList struct {
	Call string `yaml:"call"`
	Each string `yaml:"each"`
	// ID is the part's number, which an entry in the queue can name.
	ID string `yaml:"id"`
	// Name is what to call a part. Its placeholders come from the part.
	Name string `yaml:"name"`
	// Only picks the parts that somebody wants.
	Only []Test `yaml:"only"`
	// Due finds when the part comes out. Before that, it isn't missing.
	Due string `yaml:"due"`
	// Got is true for a part that is here, and File finds its file.
	Got  *Test  `yaml:"got"`
	File string `yaml:"file"`
}

// A Queue is the list of everything that the app is downloading. Croft asks for
// it once, and finds the entries of each item in it.
type Queue struct {
	Call string `yaml:"call"`
	Each string `yaml:"each"`
	// Only picks the entries that count.
	Only []Test `yaml:"only"`
	// Item finds the number of the item in an entry, and ItemID the same number
	// in the item itself. Part finds the number of the part, if the entry has one.
	Item   string `yaml:"item"`
	ItemID string `yaml:"item_id"`
	Part   string `yaml:"part"`
	// Size and Left find how big the download is, and how much is still to come.
	Size string `yaml:"size"`
	Left string `yaml:"left"`
	// Client finds the app's own name for the download client.
	Client string `yaml:"client"`
}

// A Search makes the app look for a download of one item again. {id} in it is
// the app's own number for the item.
type Search struct {
	// Call starts the search. It has {id} in its body.
	Call string `yaml:"call"`
	// One gives the item by itself, in the same form as in the list. ID finds
	// the number in it.
	One string `yaml:"one"`
	ID  string `yaml:"id"`
	// Took is true for an answer that says that the app will search. Some apps
	// answer a refusal the same way, and Refusal finds their reason.
	Took    *Test  `yaml:"took"`
	Refusal string `yaml:"refusal"`
	// Say is what Croft asks, as a step of a plan. The plan's title names the item.
	Say string `yaml:"say"`
}

// About finds the title of an entry. Croft asks only about the entries that Only picks out.
type About struct {
	Call string `yaml:"call"`
	Only []Test `yaml:"only"`
}

// A State is how it goes with something that somebody asked for.
type State string

// The states that a pack can name.
const (
	// Stuck means that a person may have to do something.
	Stuck State = "stuck"
	// Waiting means that it is on its way, or that it isn't out yet.
	Waiting State = "waiting"
	// Approval means that somebody has to say yes first.
	Approval State = "approval"
	// Failed means that it won't arrive by itself.
	Failed State = "failed"
)

// States lists them.
var States = []State{Stuck, Waiting, Approval, Failed}

// A Stop is a reason why an item gets no further. Only tests the item, or with
// Queued, each of its downloads. Without Only, it always fits.
type Stop struct {
	Queued bool   `yaml:"queued"`
	Only   []Test `yaml:"only"`
	Say    string `yaml:"say"`
	// Short says it in a few words, without the title. {progress} is how much of
	// the download is here, such as "40%".
	Short string `yaml:"short"`
	// State is Stuck if the pack doesn't say.
	State State `yaml:"state"`
	// Search means that a new search can help an item that stopped here.
	Search bool `yaml:"search"`
	// Quote finds the app's own words about it.
	Quote string `yaml:"quote"`
	// After names checks that can explain it when they are broken.
	After []string `yaml:"after"`
}

// Lacks is what to say when the app doesn't have the item. After works as in a Stop.
type Lacks struct {
	Say   string   `yaml:"say"`
	After []string `yaml:"after"`
}

// Connect says how to link the app to another app that offers a given API.
type Connect struct {
	Call string `yaml:"call"`
	Undo string `yaml:"undo"`
	// Kind tells this entry from another one that leads to the same app.
	Kind *Test `yaml:"kind"`
	// On is for an entry that Call adds switched off, because this app refuses the
	// other one until that is ready.
	On   *SwitchOn `yaml:"on"`
	Look *Look     `yaml:"look"`
	// Link is the name of the link that shows the entry, for an app that has more
	// than one link for a job.
	Link string `yaml:"link"`
	// Before are calls that the app wants right before Call.
	Before []string `yaml:"before"`
	// Chosen finds what a person chose already, for an app that would lose it. The
	// entry passes one of these tests, and Croft then leaves the app as it is.
	Chosen []Test `yaml:"chosen"`
}

// SwitchOn says how to switch on an entry that is there. Call replaces the whole
// entry, and At is the field that has to be true.
type SwitchOn struct {
	Call string `yaml:"call"`
	At   string `yaml:"at"`
}

// A Look asks the app for something about the other one before it connects them,
// such as the number that the other app gives a person. It changes nothing.
// Exactly one item may pass the tests in Only. The body of the call that connects
// them can use it, as in {found id}.
type Look struct {
	Call string `yaml:"call"`
	Each string `yaml:"each"`
	Only []Test `yaml:"only"`
	// Or has the tests for the second choice, if nothing passes the ones in Only.
	Or []Test `yaml:"or"`
	// OrFirst is for a preference, such as a quality. Croft then takes the first
	// item that passes, or else the first of all.
	OrFirst bool `yaml:"or_first"`
}

// First is a call that a new app needs once, such as the one that adds its
// library folder.
type First struct {
	Call string `yaml:"call"`
	// What names it in a sentence.
	What string `yaml:"what"`
	// List is the call that shows whether it has happened, Each is where the
	// entries are in its answer, and Same finds the right one.
	List string `yaml:"list"`
	Each string `yaml:"each"`
	Same []Test `yaml:"same"`
	// With is an API that another app offers. Croft does this only in a stack with
	// such an app, and after what that app needs itself.
	With string `yaml:"with"`
	// Folder is a folder such as library/music. Croft does this only in a stack
	// where an app makes that one.
	Folder string `yaml:"folder"`
	// Then is a post call for once the entry is there, such as the one that looks
	// for books in a new library. The entry fills its placeholders.
	Then string `yaml:"then"`
	// When is for a call with With that has a place of its own: before the apps are
	// connected, or after the accounts that a person typed. If the other app gets
	// one of those, Croft makes the last ones again.
	When When `yaml:"when"`
	// Of finds the entry that Call is about, for a post with a placeholder.
	Of []Test `yaml:"of"`
	// Says is a pattern in the answer to Call when it worked. It is for an app that
	// always answers with 200, and keeps what it got either way. Croft then undoes it.
	Says string `yaml:"says"`
	// On is for an entry that Call adds switched off.
	On *SwitchOn `yaml:"on"`
	// InMount is for what a stack needs only if its library is in a mount, or if a
	// person tries the other app next to the one they have.
	InMount bool `yaml:"in_mount"`
	// Undo is the call that takes the entry away again.
	Undo string `yaml:"undo"`
	// Note is a sentence for the plan about what else the call sets off.
	Note string `yaml:"note"`
	// Chosen finds what a person chose in place of Same, where there is room for
	// one only. Croft then leaves it.
	Chosen *Test `yaml:"chosen"`
}

// When says where a First comes. Without it, that is right after the connections.
type When string

// The places for a First.
const (
	Early When = "early"
	Last  When = "last"
)

// People says who uses a media server. Owner finds the people who manage it.
type People struct {
	Call  string `yaml:"call"`
	Each  string `yaml:"each"`
	Name  string `yaml:"name"`
	Owner []Test `yaml:"owner"`
}

// History says how an app copies watch history between the media servers that it
// is connected to. Each server has an entry in the answer to Servers.
type History struct {
	Servers string `yaml:"servers"`
	Each    string `yaml:"each"`
	// ID is the field with the ID of the server's pack.
	ID string `yaml:"id"`
	// Reads and Writes are the fields that say whether the app reads from the
	// server, and whether it writes to it. Direct sets both, from {reads} and {writes}.
	Reads  string `yaml:"reads"`
	Writes string `yaml:"writes"`
	Direct string `yaml:"direct"`
	// Read copies once from a server, and Write once to {peer.id} and no other.
	Read  Once `yaml:"read"`
	Write Once `yaml:"write"`
	// Hourly are the calls that make the app go on by itself, in both directions
	// that the servers allow.
	Hourly []string `yaml:"hourly"`
}

// Once is a copy that Croft starts. The server's entry passes Done when it has
// worked, and Then comes after that.
type Once struct {
	Calls []string `yaml:"calls"`
	Done  []Test   `yaml:"done"`
	Then  []string `yaml:"then"`
}

// Backup lists what to copy while the app is stopped.
type Backup struct {
	Include []string `yaml:"include"`
	Skip    []string `yaml:"skip"`
}

// Breaking warns about a version that is hard to go back from.
type Breaking struct {
	Version string `yaml:"version"`
	Say     string `yaml:"say"`
}
