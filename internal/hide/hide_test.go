package hide_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/hide"
)

// Each of these has "s3cr" in every part that nobody may see, or lists the parts
// in leaks. keeps is what a reader still needs.
func TestText(t *testing.T) {
	for _, tt := range []struct {
		name, text string
		leaks      []string
		keeps      []string
	}{
		{name: "a key in JSON", text: `{"apiKey": "s3cr", "port": 80}`, keeps: []string{`"port": 80`}},
		{name: "a key in JSON in a text", text: `body: "{\"apiKey\":\"s3cr et\",\"port\":80}"`, keeps: []string{"port"}},
		{name: "a list of keys", text: `{"apiKeys": ["s3cr1", "s3cr2"], "port": 80}`, keeps: []string{`"port": 80`}},
		{name: "a token with parts", text: `{"token": {"value": "s3cr", "kind": "s3cr"}, "port": 80}`, keeps: []string{`"port": 80`}},
		{name: "a login in JSON", text: `"auth": {"user": "s3cr", "password": "s3cr"}`},
		{name: "a key in XML", text: `<ApiKey>s3cr</ApiKey><Port>80</Port>`, keeps: []string{"<Port>80</Port>"}},
		{name: "a key in an XML attribute", text: `<server accessToken="s3cr" port="80"/>`, keeps: []string{`port="80"`}},
		{name: "a key in an address", text: `GET http://films:80/api?apikey=s3cr&t=caps HTTP/1.1`, keeps: []string{"http://films:80/api", "t=caps"}},
		{name: "an address in an address", text: `GET /go?to=http%3A%2F%2Ffilms%2F%3Fapikey%3Ds3cr%26t%3Dcaps`, keeps: []string{"GET /go"}},
		{name: "a header", text: `X-Api-Key: s3cr`},
		{name: "a bearer token", text: `Authorization: Bearer s3cr.s3cr`},
		{name: "a basic login", text: `authorization: Basic czNjcjpzM2Ny==`, leaks: []string{"czNj"}},
		{name: "a digest login", text: `Authorization: Digest username="s3cr", realm="s3cr", response="s3cr"`},
		{name: "a header in a command", text: `curl -H "Authorization: Bearer s3cr" http://films/`, keeps: []string{"curl"}},
		{name: "a cookie", text: `Cookie: theme=s3cr; SID=s3cr`},
		{name: "a session", text: `PHPSESSID=s3cr; path=/`},
		{name: "a session of another kind", text: `opened JSESSIONID=s3cr for 10.0.0.2`, keeps: []string{"10.0.0.2"}},
		{name: "a session number", text: `session_id: s3cr closed`, keeps: []string{"closed"}},
		{name: "a short session number", text: `sid=s3cr`},
		{name: "a password with odd signs", text: `password=s3cr(4&3dor for sam`, leaks: []string{"4&3"}},
		{name: "a password in a sentence", text: `The password is s3cr, change it`, keeps: []string{"change it"}},
		{name: "a password after an option", text: `run --password s3cr --port 80`, keeps: []string{"--port 80"}},
		{name: "a claim", text: `PLAYER_CLAIM=claim-s3crAbCdEf`},
		{name: "a code to sign in", text: `otp: s3cr`},
		{name: "a login to a news server", text: `> AUTHINFO PASS s3cr`, keeps: []string{"AUTHINFO PASS"}},
		{name: "a name for a news server", text: `authinfo user s3cr`},
		{name: "a login after an option", text: `curl -u sam:s3cr http://films:80/`, leaks: []string{"sam"}, keeps: []string{"http://films:80/"}},
		{name: "a login after a long option", text: `curl --user=sam:s3cr http://films:80/`, leaks: []string{"sam"}, keeps: []string{"http://films:80/"}},
		{name: "a user of a container", text: `docker run -u 1000:1000 films`, keeps: []string{"-u 1000:1000 films"}},
		{name: "a passkey", text: `http://films/announce?passkey=s3cr&port=80`, keeps: []string{"port=80"}},
		{name: "a signed address", text: `/film.mkv?sig=s3cr&e=1`, keeps: []string{"e=1"}},
		{name: "a login in an address", text: `sql://sam:s3cr@db:5432/app`, leaks: []string{"sam:"}, keeps: []string{"db:5432/app"}}, //nolint:gosec // The password is made up.
		{name: "a login with odd signs in an address", text: `sql://sam:s3cr/s3cr@s3cr@db:5432/app`, leaks: []string{"sam:"}, keeps: []string{"db:5432/app"}},
		{name: "a login without a scheme", text: `connect to sam:s3cr@tcp(db:3306)/app`, leaks: []string{"sam:"}, keeps: []string{"tcp(db:3306)/app"}},
		{name: "an email address", text: `sent to sam.s3cr+tv@example.org now`, leaks: []string{"sam", "example.org"}, keeps: []string{"sent to", "now"}},
		{name: "an email address in an address", text: `/login?as=s3cr%40example.org`, leaks: []string{"example"}},
		{name: "a signed token", text: `got eyJhbGciOiJIUzI1.eyJzdWIiOiIx.c2lnbmF0dXJl`, leaks: []string{"eyJ", "c2ln"}},
		{name: "a long random text", text: `using aB3dE5fG7hJ9kL2m today`, leaks: []string{"aB3dE5"}, keeps: []string{"today"}},
		{name: "a random text with signs that join words", text: `using aB3_dE5f-G7hJ9kL2mN4 today`, leaks: []string{"aB3", "dE5f", "G7hJ"}, keeps: []string{"today"}},
		{name: "a long number and letters", text: `using abcdef0123456789abcd`, leaks: []string{"abcdef01"}},
		{name: "a random text in groups", text: `id 01234567-89ab-cdef-0123-456789abcdef`, leaks: []string{"4567"}},
		{name: "random text with signs", text: `wg yAnz5TF+lXXJte14tji3zlMNq/hd2rYUIgJBgB3fBmk= up`, leaks: []string{"yAnz", "fBmk"}, keeps: []string{"up"}},
		{name: "more random text with signs", text: `k MIIEvQIBADANBgkqhkiG9w0B+QEFAASC/abc9DefGh1jKlmNoP4 end`, leaks: []string{"MIIE", "ASC"}, keeps: []string{"end"}},
		{name: "the address of the house", text: `peer 81.2.69.142:51820 from 192.168.1.20:80`, leaks: []string{"81.2"}, keeps: []string{"192.168.1.20:80"}},
		{name: "the address of the house in another form", text: `peer [2a00:23c6:1::15]:443 and fd00::1 at 12:34:56`, leaks: []string{"2a00", "::15"}, keeps: []string{"fd00::1", "12:34:56"}},
		{name: "an address inside another one", text: `from ::ffff:81.2.69.142 and ::ffff:10.0.0.2`, leaks: []string{"81.2"}, keeps: []string{"::ffff:10.0.0.2"}},
		{name: "the number of a network card", text: `lease for 3c:22:fb:01:02:aa`, leaks: []string{"3c:22"}},
		{name: "an address on the internet", text: `failed: https://dl.example.com/d/S3CR12/Film.mkv?x=1 (503)`, leaks: []string{"example", "S3CR", "Film"}, keeps: []string{"failed: https://", "(503)"}},
		{name: "a name on the internet", text: `can't connect to news.example.com:563`, leaks: []string{"example"}, keeps: []string{"can't connect to"}},
		{name: "a name that gives the address of the house", text: `from 81-2-69-142.isp.example.net`, leaks: []string{"81-2", "isp"}},
		{name: "a password that is half hidden", text: `password=[hidden]&s3cr for sam`, keeps: []string{"for sam"}},
		{name: "colours in a key", text: "apikey=s3\x1b[31mcr", leaks: []string{"s3", "cr"}},
		{name: "letters without a width in a key", text: "api\u200bkey=s3cr"},
		{name: "a sign that changes the letter before it", text: "api\ufe0fkey=s3\U000e0101cr"},

		// Hiding too much is safe, but these are what somebody looks for.
		{name: "an app's name on the network", text: `Connection refused (films:80)`, keeps: []string{"Connection refused (films:80)"}},
		{name: "an address at home", text: `GET http://films.lan:80/web/index.html 404`, keeps: []string{"http://films.lan:80/web/index.html 404"}},
		{name: "a name in code", text: `System.Net.Http.HttpRequestException: Connection refused`, keeps: []string{"System.Net.Http.HttpRequestException: Connection refused"}},
		{name: "a release", text: `Imported The.Long.Film.2020.1080p.WEB.H264-GROUP.mkv`, keeps: []string{"The.Long.Film.2020.1080p.WEB.H264-GROUP.mkv"}},
		{name: "a long name with signs", text: `Restarting films-and-shows-2024_v2 and Media-Server-Of-Sam-12`, keeps: []string{"films-and-shows-2024_v2 and Media-Server-Of-Sam-12"}},
		{name: "a time in a name", text: `backup_2026-12-21T21-14-00Z.tar`, keeps: []string{"backup_2026-12-21T21-14-00Z.tar"}},
		{name: "an exit code", text: `exit code: 137, status=503`, keeps: []string{"exit code: 137, status=503"}},
		{name: "a version", text: `Version 5.14.0.9383 on Linux 6.8.0-155`, keeps: []string{"5.14.0.9383"}},
		{name: "a folder", text: `Access to /srv/media/films/A Film (2020) is denied`, keeps: []string{"/srv/media/films/A Film (2020) is denied"}},
		{name: "where images come from", text: `from ghcr.io/example/films:1`, keeps: []string{"ghcr.io/example/films:1"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := (*hide.Hider)(nil).Text(tt.text)
			for _, leak := range append(tt.leaks, "s3cr", "S3CR") {
				if strings.Contains(got, leak) {
					t.Errorf("%q still has %q", got, leak)
				}
			}
			for _, keep := range tt.keeps {
				if !strings.Contains(got, keep) {
					t.Errorf("%q lost %q", got, keep)
				}
			}
			if again := (*hide.Hider)(nil).Text(got); again != got {
				t.Errorf("a second time gives %q, not %q", again, got)
			}
		})
	}
}

// A secret can go on in the next line, and Docker puts a time before each one.
func TestLines(t *testing.T) {
	const key = "correct-horse-battery"
	h := hide.New([]string{key, "short"}, nil)
	for _, tt := range []struct {
		name  string
		lines []string
		keeps []string
	}{
		{"a value below its name", []string{"password:", "  s3cr", "ready"}, []string{"ready"}},
		{"a value below its name in JSON", []string{`"apiKey":`, `  "s3cr",`, `"port": 80`}, []string{`"port": 80`}},
		{"a list", []string{`"tokens": [`, `  "s3cr1",`, `  "s3cr2"`, `],`, `"port": 80`}, []string{`"port": 80`}},
		{"an object", []string{`"token": {`, `  "value": "s3cr"`, `},`, `"port": 80`}, []string{`"port": 80`}},
		{"a text in quotes", []string{`password="s3cr`, `s3cr more s3cr"`, "ready"}, []string{"ready"}},
		{"a wrapped key", []string{"apikey=s3crAbcd1234", "s3crEfgh5678", "it is ready"}, []string{"it is ready"}},
		{"a private key", []string{"-----BEGIN PRIVATE KEY-----", "s3cr", "ab/s3cr==", "-----END PRIVATE KEY-----", "ready"}, []string{"ready"}},
		{"the end of a private key", []string{"s3crKq9/Zb+7Tq1Lw8Xy2Vn4Rc6Md0Ps3Ht5Jg7Fk/Wq1", "-----END PRIVATE KEY-----", "ready"}, []string{"ready"}},
		{"a header", []string{"Authorization:", "Bearer s3cr", "ready"}, []string{"ready"}},
		{"cookies", []string{"Set-Cookie:", "  a=s3cr; b=s3cr", "ready"}, []string{"ready"}},
		{"a key that Croft knows", []string{"I use correct-", "horse-bat", "tery now"}, []string{"I use", "now"}},
		{"a quote that never ends", append([]string{`password="s3cr`}, slices.Repeat([]string{"words"}, 60)...), []string{"words"}},
	} {
		for _, stamp := range []string{"", "2026-12-21T21:14:00.123456789Z "} {
			t.Run(tt.name+stamp, func(t *testing.T) {
				var lines []string
				for _, line := range tt.lines {
					lines = append(lines, stamp+line)
				}
				before := slices.Clone(lines)
				got := h.Lines(lines)
				all := strings.Join(got, "\n")
				if len(got) != len(lines) || !slices.Equal(lines, before) {
					t.Fatalf("got %d lines from %d, or changed them", len(got), len(lines))
				}
				for _, leak := range []string{"s3cr", "horse", "tery"} {
					if strings.Contains(all, leak) {
						t.Errorf("%q still has %q", got, leak)
					}
				}
				for _, keep := range tt.keeps {
					if !strings.Contains(all, keep) {
						t.Errorf("%q lost %q", got, keep)
					}
				}
				for _, line := range got {
					if !strings.HasPrefix(line, stamp) {
						t.Errorf("%q lost its time", line)
					}
				}
			})
		}
	}
}

func TestServices(t *testing.T) {
	h := hide.New(nil, []hide.Service{
		{Label: "[service 1]", Names: []string{"NZB One", "api.nzbone.example.com"}},
		{Label: "[service 2]", Names: []string{"DS"}},
		{Label: "[service]", Names: []string{"realdebrid", "nzbone"}},
	})
	for text, want := range map[string]string{
		"NZB One is down":                          "[service 1] is down",
		"nzb.one and nzb-one":                      "[service 1] and [service 1]",
		"ask https://api.nzbone.example.com/x?y=1": "ask https://[service 1]",
		"to api.nzbone.example.com:443":            "to [service 1]:443",
		"Real-Debrid, real_debrid and RealDebrid":  "[service], [service] and [service]",
		"DS failed, and ds and ADS didn't":         "[service 2] failed, and ds and ADS didn't",
		"[NZB One] failed":                         "[[service 1]] failed",
	} {
		if got := h.Text(text); got != want {
			t.Errorf("%q gives %q, want %q", text, got, want)
		}
	}
}
