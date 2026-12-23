package engine_test

import (
	"testing"

	"github.com/jackellisw/croft/internal/engine"
)

func TestStepCommand(t *testing.T) {
	tests := []struct {
		step engine.Step
		want string
	}{
		{engine.Step{Do: engine.Start, Container: "films"}, "docker start films"},
		{engine.Step{Do: engine.Unpause, Container: "films"}, "docker unpause films"},
		{engine.Step{Do: engine.Restart, Container: "films"}, "docker restart films"},
		{engine.Step{Do: engine.Unmount, Container: "films", Image: "sha256:1f", Path: "/srv/mnt/remote"},
			"docker run --rm --pull never --network none --user 0 --cap-drop ALL --cap-add SYS_ADMIN --cap-add DAC_READ_SEARCH" +
				" --mount type=bind,source=/srv/mnt,target=/croft,bind-propagation=rshared --entrypoint umount sha256:1f -l /croft/remote"},
	}
	for _, tt := range tests {
		if got := tt.step.Command(); got != tt.want {
			t.Errorf("got  %s\nwant %s", got, tt.want)
		}
		if tt.step.Say() == "" {
			t.Errorf("%s says nothing", tt.step.Do)
		}
	}
	if got := (engine.Step{Do: "rm", Container: "films"}).Docker(); got != nil {
		t.Errorf("an unknown action gave %q", got)
	}
}

// A list gives a web form the same field more than once.
func TestWebFormWithAList(t *testing.T) {
	body, err := engine.WebForm([]byte(`{"a": ["x", "y"], "b": true, "c": "true", "d": 1}`))
	if want := "a=x&a=y&b=1&c=true&d=1"; err != nil || string(body) != want {
		t.Errorf("got %s, %v, want %s", body, err, want)
	}
}
