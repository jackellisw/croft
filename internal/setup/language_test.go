package setup_test

import (
	"testing"

	"github.com/jackellisw/croft/internal/setup"
)

func TestLanguage(t *testing.T) {
	for _, tt := range []struct {
		called []string
		want   string
	}{
		{[]string{"de-AT"}, "de"},
		{[]string{"", "fr_FR.UTF-8"}, "fr"},
		{[]string{"pt-BR"}, "pt-BR"},
		{[]string{"pt-PT"}, "pt"},
		{[]string{"zh-Hant-HK"}, "zh-TW"},
		{[]string{"zh-CN"}, "zh"},
		{[]string{"nb-NO"}, "no"},
		{[]string{"C.UTF-8", "POSIX"}, ""},
		{[]string{`x"},{`, "sv"}, "sv"},
		{nil, ""},
	} {
		if got := setup.Language(tt.called...); got != tt.want {
			t.Errorf("%q is %q, want %q", tt.called, got, tt.want)
		}
	}
}
