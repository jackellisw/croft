package api

import "net/http"

// A Wanted is the stack that a person puts together on the page.
type Wanted struct {
	Folder string   `json:"folder"`
	Apps   []string `json:"apps"`
	// Speed is one of the paces in internal/pack.
	Speed string `json:"speed"`
	// Quality is the ID of one of the choices in Choices.Quality. Without it, a stack
	// keeps what it has. A new one gets the usual choice if it has the app for it.
	Quality string `json:"quality,omitempty"`
	// Language is what the browser calls the person's language, such as "de-AT".
	Language string `json:"language"`
	// Open says whether other devices at home can open the apps that get the
	// person's login. They can, unless it is false.
	Open *bool `json:"open"`
	// Typed holds the files that the person hands over, by app, and the accounts,
	// by a name such as "login.password". They hold keys and passwords. So they
	// must not get into a log, a plan or an answer.
	Typed map[string]string `json:"typed"`
}

// Choices is what a person can choose from.
type Choices struct {
	// Why says why Croft can't build a stack here. It is empty if it can.
	Why string `json:"why"`
	// Folder is where the stack goes if the person doesn't mind, and Room how much fits there.
	Folder string `json:"folder"`
	Room   string `json:"room"`
	// Machine describes this server in a sentence, and Fits is the pace that
	// suits it. Both are empty if Croft can't tell.
	Machine string   `json:"machine"`
	Fits    string   `json:"fits"`
	Apps    []Choice `json:"apps"`
	// Accounts are what Croft can put in the apps for the person.
	Accounts []Account `json:"accounts"`
	// Quality is nil if no app can bring it about.
	Quality *Quality `json:"quality"`
}

// Quality asks how good films and shows should be.
type Quality struct {
	// App is the ID of the app that brings it about, and Name what people call it.
	// Croft adds that app if the person picks a quality.
	App     string          `json:"app"`
	Name    string          `json:"name"`
	Choices []QualityChoice `json:"choices"`
	// For lists the IDs of the apps that can use it. Without one of them, there is
	// nothing to ask.
	For []string `json:"for"`
}

// A QualityChoice is one answer. Size says about how much room a film takes.
type QualityChoice struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Say   string `json:"say"`
	Size  string `json:"size"`
	Usual bool   `json:"usual"`
}

// An Account is something to type once.
type Account struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	Say    string  `json:"say"`
	Fields []Field `json:"fields"`
	// Needed means that an app can't start without it.
	Needed bool `json:"needed,omitempty"`
	// Many means that the person can have several. Then the names in Typed have an
	// ID in them, such as "usenet-provider@example.password". It is the ID of one
	// of Known, or "other", "other-2" and so on.
	Many  bool      `json:"many,omitempty"`
	Known []Service `json:"known,omitempty"`
}

// A Service is one whose address Croft knows. The person doesn't have to type
// what is in Values. An empty value means that the service has no such thing.
type Service struct {
	ID     string            `json:"id"`
	Name   string            `json:"name"`
	Site   string            `json:"site"`
	Values map[string]string `json:"values"`
	// The rest is only there for a scraper. Short says what it is, and OnlyFilms
	// that it finds no music and no books.
	Short     string      `json:"short,omitempty"`
	OnlyFilms bool        `json:"only_films,omitempty"`
	Key       *ServiceKey `json:"key,omitempty"`
}

// A ServiceKey says how to ask for the key of a service.
type ServiceKey struct {
	Name string `json:"name"`
	Why  string `json:"why"`
	Say  string `json:"say"`
	// Same is the ID of an account of an app that wants the same key.
	Same string `json:"same,omitempty"`
}

// A Field is one part of an account.
type Field struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Note   string `json:"note"`
	Secret bool   `json:"secret"`
	// Usual is what the field holds at first.
	Usual string `json:"usual"`
	// Options are the only answers, if there are any.
	Options []Option `json:"options,omitempty"`
	// Optional fields can stay empty.
	Optional bool `json:"optional,omitempty"`
}

// An Option is one answer to choose. ID is what to send.
type Option struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// A Choice is one app.
type Choice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Job  string `json:"job"`
	// Source is how films arrive through it, for a download client.
	Source string `json:"source"`
	Short  string `json:"short"`
	Say    string `json:"say"`
	// Usual is true for the app that Croft suggests for the job.
	Usual bool `json:"usual"`
	// OnlyFilms means that it is no use to somebody who wants no films or shows.
	OnlyFilms bool   `json:"only_films,omitempty"`
	Takes     *Takes `json:"takes"`
	// Speed means that the speed of the stack makes a difference to it.
	Speed bool `json:"speed,omitempty"`
	// Alone means that films and shows can come from no other download client in
	// the same stack.
	Alone bool `json:"alone,omitempty"`
	// Also is a second source that the app takes, if the person has an account for it.
	Also string `json:"also,omitempty"`
	// Accounts names the ones that the app can use.
	Accounts []string `json:"accounts"`
}

// Takes is a file that the app needs from the person.
type Takes struct {
	Name string `json:"name"`
	Say  string `json:"say"`
	File string `json:"file"`
}

// A Review says in short what a new stack is made of. The steps of the plan have it all.
type Review struct {
	Apps    []string `json:"apps"`
	Folders []Place  `json:"folders"`
	Compose string   `json:"compose"`
	Links   []string `json:"links"`
	// Accounts says which app gets which account.
	Accounts []string `json:"accounts"`
	Access   []string `json:"access"`
	// Open names the apps that other devices at home can open, and Shut those that
	// stay on the server because Croft can't give them a login.
	Open []string `json:"open"`
	Shut []string `json:"shut"`
	// Ports says where each app answers on this machine.
	Ports []Port `json:"ports"`
	// WarmUp means that Croft reads the start of what's next in this stack.
	WarmUp bool `json:"warm_up"`
}

// A Port is where an app answers on this machine.
type Port struct {
	App  string `json:"app"`
	Port int    `json:"port"`
}

// A Place is a folder, and what it is for.
type Place struct {
	Path string `json:"path"`
	Say  string `json:"say"`
}

func choices(mux *http.ServeMux, desk Desk) {
	mux.HandleFunc("GET /api/setup", func(w http.ResponseWriter, r *http.Request) {
		found, err := desk.Choices(r.Context())
		answer(w, found, err)
	})
}
