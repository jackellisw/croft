package setup

import "testing"

// Some apps take only an email address as a name. Croft makes one from any name.
func TestEmailFor(t *testing.T) {
	for name, want := range map[string]string{
		"sam": "sam@croft.invalid", "Sam Smith": "sam.smith@croft.invalid", "O'Neil": "o.neil@croft.invalid", "..sam": "sam@croft.invalid",
		"sam@example.com": "sam@example.com", "sam@home": "sam.home@croft.invalid", "Ζωή": "me@croft.invalid",
	} {
		if got := emailFor(name); got != want {
			t.Errorf("%q becomes %q, want %q", name, got, want)
		}
	}
}
