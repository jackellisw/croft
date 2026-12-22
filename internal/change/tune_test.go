package change_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/pack"
)

func TestTune(t *testing.T) {
	const wasSlow = `{"speed":{"pace":"slow","other":1}}`
	saves := func(w http.ResponseWriter, body string, now *string) { *now = body }
	tests := []struct {
		name, has string
		// late is how many calls the app is still too busy for.
		late   int
		answer func(w http.ResponseWriter, body string, now *string)
		fresh  bool
		result history.Result
		say    string
		after  string
		left   int
	}{
		{name: "it works", has: wasSlow, answer: saves, result: history.Worked, say: "Your apps are on Fastest.", after: `{"speed":{"other":1,"pace":"fast"}}`},
		{name: "somebody was quicker", has: `{"speed":{"pace":"odd"}}`, answer: saves, result: history.Failed, say: "the pace of Asker isn't Slow any more", after: `{"speed":{"pace":"odd"}}`},
		{
			name: "the app says yes and does nothing", has: wasSlow, answer: func(http.ResponseWriter, string, *string) {},
			result: history.Undone, say: "but the pace didn't change to Fast", after: wasSlow,
		},
		{
			name: "the app says no", has: wasSlow, answer: func(w http.ResponseWriter, _ string, _ *string) {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"error":"own-key is bad"}`)
			},
			result: history.Failed, say: `HTTP status 400 and "(hidden) is bad"`, after: wasSlow,
		},
		{
			name: "the app saves it and then says no", has: wasSlow, answer: func(w http.ResponseWriter, body string, now *string) {
				*now = body
				if strings.Contains(body, "fast") {
					w.WriteHeader(http.StatusBadRequest)
				}
			},
			result: history.Undone, say: "Croft put back how it was.", after: `{"speed":{"other":1,"pace":"slow"}}`,
		},
		{name: "a new app that needs a while", has: wasSlow, late: 3, answer: saves, fresh: true, result: history.Worked, after: `{"speed":{"other":1,"pace":"fast"}}`},
		{name: "a new app with a choice of a person", has: `{"speed":{"pace":"odd"}}`, answer: saves, fresh: true, result: history.Worked, after: `{"speed":{"pace":"odd"}}`, left: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			now, late := tt.has, tt.late
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch late--; {
				case late >= 0:
					w.WriteHeader(http.StatusServiceUnavailable)
				case r.Method == http.MethodGet:
					_, _ = io.WriteString(w, now)
				default:
					body, _ := io.ReadAll(r.Body)
					tt.answer(w, string(body), &now)
				}
			}))
			defer server.Close()
			step := engine.Step{Do: engine.Tune, Container: "asker", Tuning: &engine.Tuning{
				App: "Asker", Name: "pace", Read: "/settings", At: "speed.pace", From: json.RawMessage(`"slow"`), To: json.RawMessage(`"fast"`), Was: "Slow", Will: "Fast",
				Method: http.MethodPost, Path: "/settings", Body: map[string]any{"speed": "{answer speed}"}, New: tt.fresh,
			}}
			back, ok := engine.Undo([]engine.Step{step})
			if !ok {
				t.Fatal("Croft can't take this back")
			}
			s := &stack{
				looks: []engine.Report{report()}, settle: 5 * time.Second,
				open: func(context.Context, string) (engine.Door, error) {
					return engine.Door{URL: server.URL, Key: "own-key"}, nil
				},
				again: func(context.Context) (change.Plan, error) {
					return change.Build(change.Plan{Title: "Switch.", Steps: []engine.Step{step}, Back: back, Done: "Your apps are on Fastest."}), nil
				},
			}
			out, _, err := s.apply(t, t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if out.Result != tt.result || !strings.Contains(out.Say, tt.say) || now != tt.after || len(out.Left) != tt.left {
				t.Errorf("got %s %q and %v with %s, want %s %q with %s", out.Result, out.Say, out.Left, now, tt.result, tt.say, tt.after)
			}
		})
	}
}

func TestNoSpeedPlan(t *testing.T) {
	for _, tt := range []struct {
		pace pack.Pace
		now  engine.Speeds
		want string
	}{
		{pack.Fastest, engine.Speeds{Changes: true}, "is on Fastest already"},
		{pack.Fastest, engine.Speeds{}, "no speed setting that Croft can change"},
		{pack.Light, engine.Speeds{Unseen: []string{"Asker"}}, "can't see the settings of Asker"},
		{"warp", engine.Speeds{}, "doesn't know that speed setting"},
	} {
		if _, err := change.Speed(report(), tt.now, tt.pace); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("got %v for %s, want %q", err, tt.pace, tt.want)
		}
	}
}
