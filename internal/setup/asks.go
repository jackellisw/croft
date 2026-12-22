package setup

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// Asks lists what only one app needs to know: its own questions, and the sign-in
// for its image.
func Asks(p pack.Pack) []pack.Question {
	if p.Run == nil {
		return nil
	}
	list := slices.Clone(p.Run.Asks)
	if p.Run.SignIn != nil {
		list = append(list, AskSignIn(p))
	}
	return list
}

// AskSignIn is the question for the sign-in that p's image needs.
func AskSignIn(p pack.Pack) pack.Question {
	in := p.Run.SignIn
	return pack.Question{
		Ask: pack.Ask(engine.AskSignIn(p)), Name: in.Name, What: "your " + in.Name, Say: in.Say,
		Fields: []pack.Field{
			{ID: "name", Name: in.User},
			{ID: "token", Name: in.Token, Note: in.Note, Secret: true},
			{
				ID: "keep", Name: "Keep it for updates", Optional: true, Options: []pack.Option{{ID: engine.Yes, Name: "Yes"}},
				Note: "Otherwise Croft deletes it after the download, and asks again for each update.",
			},
		},
	}
}

// questions are all that this stack can use an answer to. The ones that many
// apps share are always there, so that a wrong one gets a better error.
func (s Stack) questions() []pack.Question {
	list := slices.Clone(Questions)
	for _, p := range s.Apps {
		list = append(list, Asks(p)...)
	}
	return list
}

// Unanswered means that Croft can't go on before a person has typed something.
type Unanswered struct {
	// Needed are the questions without which nothing works. More are those that
	// the same apps ask, and that a person can skip.
	Needed, More []pack.Question
}

func (u Unanswered) Error() string {
	var list []string
	for _, q := range u.Needed {
		list = append(list, q.What)
	}
	return fmt.Sprintf("croft needs %s first", strings.Join(list, " and "))
}

// told reports whether the person answered a question that only one app asks.
func (s Stack) told(q pack.Question) bool {
	return slices.ContainsFunc(q.Fields, func(f pack.Field) bool { _, ok := s.own[string(q.Ask)+"."+f.ID]; return ok })
}

// unanswered finds what is missing before s can be built. An app that has its
// settings from before needs no answers for them.
func (s Stack) unanswered(added []pack.Pack, now Now) error {
	var u Unanswered
	for _, p := range s.Apps {
		fresh, err := s.fresh(p, now)
		if err != nil {
			return err
		}
		for _, q := range p.Run.Asks {
			switch {
			case s.told(q) || !fresh:
			case q.Optional:
				u.More = append(u.More, q)
			default:
				u.Needed = append(u.Needed, q)
			}
		}
		if fresh && s.takesUsenetToo(p) && !s.answered(pack.UsenetProvider) {
			i := slices.IndexFunc(Questions, func(q pack.Question) bool { return q.Ask == pack.UsenetProvider })
			u.Needed = append(u.Needed, Questions[i])
		}
	}
	for _, p := range added {
		_, err := s.signIn(p, now)
		if _, ok := errors.AsType[engine.NoSignIn](err); ok {
			u.Needed = append(u.Needed, AskSignIn(p))
		} else if err != nil {
			return err
		}
	}
	if len(u.Needed) > 0 {
		return u
	}
	return nil
}

// fresh reports whether p asks questions, and has no settings yet to answer them.
func (s Stack) fresh(p pack.Pack, now Now) (bool, error) {
	if len(p.Run.Asks) == 0 {
		return false, nil
	}
	for _, f := range p.Run.Files {
		if there, err := now.Read(s.onMachine(p, f.Path)); err != nil || there != nil {
			return false, err
		}
	}
	return true, nil
}

// signIn says how Docker gets the image of p. It is nil if Docker needs no
// sign-in, or has the image already.
func (s Stack) signIn(p pack.Pack, now Now) (*engine.SignIn, error) {
	if p.Run.SignIn == nil || now.Has(s.image(p)) {
		return nil, nil
	}
	return now.SignIns.For(p, s.image(p))
}

// download gets the image of an app that is new in the stack. One that isn't
// public is only downloaded if it isn't here, because that takes a sign-in.
func (s Stack) download(p pack.Pack, now Now) (step engine.Step, needed bool, err error) {
	if p.Run.SignIn != nil && now.Has(s.image(p)) {
		return engine.Step{}, false, nil
	}
	in, err := s.signIn(p, now)
	return engine.Step{Do: engine.Pull, Container: s.container(p), Image: s.image(p), SignIn: in}, true, err
}
