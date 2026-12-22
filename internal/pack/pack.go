// Package pack loads and checks the files that describe apps.
//
// The engine learns everything about an app from its pack. See docs/packs.md
// for the meaning of each field.
package pack

import (
	"maps"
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
	// Film is nil when Croft can't follow a film through the app.
	Film     *Film              `yaml:"film"`
	Connect  map[string]Connect `yaml:"connect"`
	First    []First            `yaml:"first"`
	Backup   *Backup            `yaml:"backup"`
	Breaking []Breaking         `yaml:"breaking"`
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
)

// Jobs lists every job, from request to playback.
var Jobs = []Job{RequestManager, SeriesManager, FilmManager, IndexerManager, DownloadClient, VPN, StreamMount, MediaServer, MusicManager, MusicServer, BookManager, BookServer, Subtitles, Statistics, ReverseProxy, Database, ChallengeSolver}

// A Source is how films arrive. Only a download client has one.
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
	case SeriesManager, FilmManager, IndexerManager:
		return Find
	case DownloadClient:
		if p.Source.Streams() {
			return Stream
		}
		return Download
	case StreamMount:
		return Stream
	case MusicManager, MusicServer:
		return Music
	case BookManager, BookServer:
		return Books
	case VPN, ReverseProxy:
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
	Image   string   `yaml:"image"`
	Version string   `yaml:"version"`
	Digest  string   `yaml:"digest"`
	UserEnv []string `yaml:"user_env"`
	// Env are variables with a fixed value. It can have the placeholders of a File, except a new key.
	Env     map[string]string `yaml:"env"`
	Ports   map[string]int    `yaml:"ports"`
	Folders map[string]string `yaml:"folders"`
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
	// Choice is what a person reads when they choose between apps for a new stack.
	Choice *Choice `yaml:"choice"`
	// Makes lists folders inside the shared folders that the app expects.
	Makes []string `yaml:"makes"`
	// Files are the first settings of a new app.
	Files []File `yaml:"files"`
	// Finish is what the user has to do in the app after its first start.
	// {page} is the address of its page.
	Finish string `yaml:"finish"`
	// Accounts are what a person can type on the page, for Croft to put in the app.
	Accounts []Account `yaml:"accounts"`
	// Left takes the place of Finish if the person typed all of them.
	Left string `yaml:"left"`
	// Permissions are what the app needs beyond an ordinary container.
	Permissions *Permissions `yaml:"permissions"`
}

// Starts reports whether Croft can start the app, and not only check it.
func (p Pack) Starts() bool { return p.Run != nil && p.Run.Image != "" }

// An Ask is an account that a person has, or makes up. Several apps can use the same one.
type Ask string

// The accounts that Croft asks for. A call can use what was typed as {login.name},
// {usenet-provider.host} and so on.
const (
	Login          Ask = "login"           // name, password
	UsenetProvider Ask = "usenet-provider" // host, port, encrypted, name, password, connections
	UsenetIndexer  Ask = "usenet-indexer"  // address, host, key
)

// Asks lists all of them.
var Asks = []Ask{Login, UsenetProvider, UsenetIndexer}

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
}

// A Try is a call whose answer has something at Wrong if the account doesn't work.
type Try struct {
	Call  string `yaml:"call"`
	Wrong string `yaml:"wrong"`
}

// A File is a settings file for an app that has never run. Text can have
// placeholders. {library} and {downloads} are the shared folders, {self.host}
// is the app's name on the network, and {random 32} is a new key of 32
// characters.
type File struct {
	Path string `yaml:"path"`
	Text string `yaml:"text"`
}

// A Choice helps a person choose the app for a job. Usual marks the one that
// Croft suggests.
type Choice struct {
	Short string `yaml:"short"`
	Say   string `yaml:"say"`
	Usual bool   `yaml:"usual"`
}

// Takes is a file that holds everything in Details, such as the one that a VPN
// provider offers. Croft checks it, and writes it where the app looks for it.
type Takes struct {
	// Name is what the user knows it by, Say where to get it, and File what to call the file.
	Name string `yaml:"name"`
	Say  string `yaml:"say"`
	File string `yaml:"file"`
	// Format is the kind of file. There is only "wireguard".
	Format string `yaml:"format"`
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
	Port   string      `yaml:"port"`
	Header string      `yaml:"header"`
	Value  string      `yaml:"value"`
	Key    []KeySource `yaml:"key"`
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
// In XML, "/@Name" at the end of At is an attribute.
type KeySource struct {
	File   string            `yaml:"file"`
	Format string            `yaml:"format"`
	Table  string            `yaml:"table"`
	Where  map[string]string `yaml:"where"`
	At     string            `yaml:"at"`
	// Inside is a path in the JSON that a database holds at At.
	Inside string `yaml:"inside"`
	Env    string `yaml:"env"`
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
	Body   map[string]any    `yaml:"body"`
	Effect Effect            `yaml:"effect"`
	Why    string            `yaml:"why"`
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
	// None is what the answer looks like when there is nothing to list, for an
	// app that then leaves the list out.
	None *Test `yaml:"none"`
	// Done says how to see that a call with the effect refresh has finished.
	Done *Done `yaml:"done"`
	// ReadsMedia marks a call that may fetch data from a paid provider.
	ReadsMedia bool `yaml:"reads_media"`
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
	// Each finds the list to look at. "." is the whole answer.
	Each string `yaml:"each"`
	Only []Test `yaml:"only"`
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
	// Topic is what the check is about, if that doesn't follow from the rest.
	Topic Topic `yaml:"topic"`
	// Short takes the place of sentences that are too long for a title.
	Short Short `yaml:"short"`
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

// A Test looks at one value. Exactly one of Is, In, NotIn and Exists is set.
// A value that is missing makes the check unknown, unless the test is Exists.
type Test struct {
	At     string `yaml:"at"`
	Is     any    `yaml:"is"`
	In     []any  `yaml:"in"`
	NotIn  []any  `yaml:"not_in"`
	Exists bool   `yaml:"exists"`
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
	// Hold says how the app keeps an entry and gives it nothing new to do.
	Hold *Hold `yaml:"hold"`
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

// ReachID is the name of the result that a link gives.
func (l Link) ReachID() string { return "reaches-" + string(l.Job) }

// A Film says how to follow one film through the app. {film} in a sentence is
// its title and year.
type Film struct {
	// Call lists films. {title} in its query is the title to look for.
	Call string `yaml:"call"`
	Each string `yaml:"each"`
	// ID finds the film's number in the catalogue that all the apps use.
	ID string `yaml:"id"`
	// IDPrefix is what stands before that number, for an app that lists the
	// numbers of several catalogues together.
	IDPrefix string `yaml:"id_prefix"`
	// Titles and Year find what the film is called. Year can also be a date.
	Titles []string `yaml:"titles"`
	Year   string   `yaml:"year"`
	// About is for an app whose list has only numbers. Then Titles and Year are
	// in the answer to this call.
	About *About `yaml:"about"`
	// File finds the saved file, as the app's container sees it.
	File string `yaml:"file"`
	// Added is when the film came into the app's list. Croft lists all the films
	// of an app that says so.
	Added string `yaml:"added"`
	// Stops say why a film gets no further. With File, they matter only while
	// there is no file. The first one that fits wins.
	Stops []Stop `yaml:"stops"`
	// Has is the sentence for a film that got through this app.
	Has string `yaml:"has"`
	// Lacks is for a film that isn't in the list.
	Lacks Lacks `yaml:"lacks"`
}

// About finds the title of an entry. Croft asks only about the entries that Only picks out.
type About struct {
	Call string `yaml:"call"`
	Only []Test `yaml:"only"`
}

// A Stop is a reason why a film gets no further. Only tests the film, or with
// Call, each entry in the answer. Without Only, it always fits.
type Stop struct {
	Call string `yaml:"call"`
	Each string `yaml:"each"`
	Only []Test `yaml:"only"`
	Say  string `yaml:"say"`
	// Quote finds the app's own words about it.
	Quote string `yaml:"quote"`
	// After names checks that can explain it when they are broken.
	After []string `yaml:"after"`
}

// Lacks is what to say when the app doesn't have the film. After works as in a Stop.
type Lacks struct {
	Say   string   `yaml:"say"`
	After []string `yaml:"after"`
}

// Connect says how to link the app to another app that offers a given API.
type Connect struct {
	Call string `yaml:"call"`
	Undo string `yaml:"undo"`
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
