//go:build rig

package rig

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"maps"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// A shelf is an app that people read or listen to books with.
type shelf struct {
	id, name string
	// folder is where its books are, in the library.
	folder string
	// rig is its address in the rig's own stack, and built the one in a stack that
	// Croft built. Without that, Croft only checks the app.
	rig, built string
	// setUp does what a person does on first start, waits until the app has found
	// the book in folder, and returns a key. It returns none if Croft has to find
	// the key itself.
	setUp func(t *testing.T, address, folder string) string
	// older is a real release from before the one in the pack, read from the
	// registry on 22 December 2026. Croft updates it.
	older [2]string
	// calibre is for an app that opens a library of Calibre. It looks for that when
	// it starts.
	calibre bool
	// blind is for an app that doesn't let Croft see where its books are.
	blind bool
}

// library is what Croft checks about the app's books: the name of the result, and
// what it says if the app sees them, or lost them.
func (a shelf) library() (id, sees, lost string) {
	if a.blind {
		return "set-up", a.name + " is set up.", ""
	}
	if a.calibre {
		return "library", a.name + " found its library.", a.name + " can't find a Calibre library."
	}
	return "library-folders", a.name + " can see its library folders.", a.name + " can't see a folder in its " + libraryName(a) + " library."
}

var shelves = []shelf{{
	id: "audiobookshelf", name: "Audiobookshelf", folder: "audiobooks",
	rig: "http://127.0.0.1:13379", built: "http://127.0.0.1:13378", setUp: setUpAudiobookshelf,
	older: [2]string{"2.39.0", "sha256:2a75a62a6f03133ec03a9464f925269fb97c9ccc2d044a469641d79297cf10ed"},
}, {
	id: "kavita", name: "Kavita", folder: "books",
	rig: "http://127.0.0.1:15001", built: "http://127.0.0.1:5000", setUp: setUpKavita,
	older: [2]string{"v0.9.1.4-ls136", "sha256:f30b05e51a96416742f4e731fdd073796f26a6331969b7bc19fc58ed793aecb0"},
}, {
	id: "komga", name: "Komga", folder: "comics",
	rig: "http://127.0.0.1:12560", built: "http://127.0.0.1:25600", setUp: setUpKomga,
	older: [2]string{"1.29.0", "sha256:c9ad2e0a0efdbb60a79b990836bd2b3d48b1f47677d2e5008579daa10a85e8e8"},
}, {
	id: "calibre-web-automated", name: "Calibre-Web Automated", folder: "calibre-automated",
	rig: "http://127.0.0.1:18083", built: "http://127.0.0.1:8083", setUp: setUpCalibreWebAutomated,
	older:   [2]string{"v4.0.7", "sha256:6900d554dcfc164250a4c90208e4277a2385f5c2dbc1bb881c5ccae2b3723d29"},
	calibre: true,
}, {
	// A library shows only once somebody signed in and said where it is.
	id: "calibre-web", name: "Calibre-Web", folder: "calibre",
	rig: "http://127.0.0.1:18084", built: "http://127.0.0.1:8084", setUp: setUpCalibreWeb,
	older:   [2]string{"0.6.28-ls414", "sha256:39dd1ddce2d6f680abeaa5377c734fb0c13b3632778eeca4a37e94806c5d8f3a"},
	calibre: true,
}, {
	id: "bookorbit", name: "BookOrbit", folder: "ebooks", rig: "http://127.0.0.1:13002", setUp: setUpBookOrbit,
}, {
	id: "grimmory", name: "Grimmory", folder: "shelf", rig: "http://127.0.0.1:16060", setUp: setUpGrimmory, blind: true,
}}

// makeBooks puts a book in each folder that the apps use. Each is made here, so
// none of them belongs to anybody.
func makeBooks(t *testing.T, library string) {
	t.Helper()
	for file, content := range map[string][]byte{
		"audiobooks/Rig Author/Rig Book/silence.wav": silence(),
		"books/Rig Author/Rig Book/rig.epub":         epub(t),
		"ebooks/Rig Author/Rig Book/rig.epub":        epub(t),
		"shelf/Rig Author/Rig Book/rig.epub":         epub(t),
		"comics/Rig Comic/Rig Comic 01.cbz":          comic(t),
	} {
		file = filepath.Join(library, file)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil { //nolint:gosec // The apps run as other users.
			t.Fatal(err)
		}
		if err := os.WriteFile(file, content, 0o644); err != nil { //nolint:gosec // The same.
			t.Fatal(err)
		}
	}
}

// silence is two seconds of sound without any, as a WAV file.
func silence() []byte {
	const rate, size = 8000, 2 * 2 * 8000
	var file bytes.Buffer
	for _, part := range []any{
		[]byte("RIFF"), uint32(36 + size), []byte("WAVEfmt "), uint32(16),
		uint16(1), uint16(1), uint32(rate), uint32(2 * rate), uint16(2), uint16(16),
		[]byte("data"), uint32(size), make([]byte, size),
	} {
		_ = binary.Write(&file, binary.LittleEndian, part) // A buffer takes everything.
	}
	return file.Bytes()
}

// packed is a ZIP file with these files, by name and content.
func packed(t *testing.T, files ...[2]string) []byte {
	t.Helper()
	var file bytes.Buffer
	z := zip.NewWriter(&file)
	for _, f := range files {
		w, err := z.CreateHeader(&zip.FileHeader{Name: f[0], Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, f[1]); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return file.Bytes()
}

// epub is a book of one line. The file "mimetype" has to come first.
//
// Source, read 22 December 2026: https://www.w3.org/TR/epub-33/
func epub(t *testing.T) []byte {
	t.Helper()
	const xml = `<?xml version="1.0" encoding="UTF-8"?>` + "\n"
	return packed(t,
		[2]string{"mimetype", "application/epub+zip"},
		[2]string{"META-INF/container.xml", xml + `<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
<rootfiles><rootfile full-path="book.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`},
		[2]string{"book.opf", xml + `<package version="3.0" unique-identifier="id" xmlns="http://www.idpf.org/2007/opf">
<metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
<dc:identifier id="id">urn:uuid:00000000-0000-4000-8000-000000000001</dc:identifier>
<dc:title>Rig Book</dc:title><dc:creator>Rig Author</dc:creator><dc:language>en</dc:language>
<meta property="dcterms:modified">2026-12-22T00:00:00Z</meta></metadata>
<manifest><item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/>
<item id="page" href="page.xhtml" media-type="application/xhtml+xml"/></manifest>
<spine><itemref idref="page"/></spine></package>`},
		[2]string{"nav.xhtml", xml + `<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops"><head><title>Rig Book</title></head>
<body><nav epub:type="toc"><ol><li><a href="page.xhtml">One</a></li></ol></nav></body></html>`},
		[2]string{"page.xhtml", xml + `<html xmlns="http://www.w3.org/1999/xhtml"><head><title>One</title></head><body><p>This book is only for a test.</p></body></html>`},
	)
}

// comic is a comic of one empty page.
func comic(t *testing.T) []byte {
	t.Helper()
	var page bytes.Buffer
	if err := png.Encode(&page, image.NewGray(image.Rect(0, 0, 200, 300))); err != nil {
		t.Fatal(err)
	}
	return packed(t, [2]string{"01.png", page.String()})
}

// setUpKomga makes the account, a library and a key. Komga looks through a new
// library by itself.
//
// Source, read 22 December 2026:
// https://github.com/gotson/komga/tree/d47baee44c8382b3d2eb66d4b65a14d1dc9d6f30/komga/src/main/kotlin/org/gotson/komga/interfaces/api/rest
func setUpKomga(t *testing.T, address, folder string) string {
	t.Helper()
	const email = "rig@example.test"
	app := service{url: address + "/api"}
	eventually(t, "Komga to start", func() error { return app.call(t, "GET", "/v1/claim", nil, nil) })
	claim, err := http.NewRequestWithContext(t.Context(), http.MethodPost, app.url+"/v1/claim", nil)
	if err != nil {
		t.Fatal(err)
	}
	claim.Header.Set("X-Komga-Email", email)
	claim.Header.Set("X-Komga-Password", rigPassword)
	res, err := http.DefaultClient.Do(claim)
	if err != nil {
		t.Fatal(err)
	}
	if _ = res.Body.Close(); res.StatusCode != http.StatusOK {
		t.Fatalf("Komga makes no account: %s", res.Status)
	}
	app.header, app.login = "Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(email+":"+rigPassword))
	app.must(t, "POST", "/v1/libraries", object{"name": "Comics", "root": folder}, nil)
	eventually(t, "Komga to find the comic", func() error {
		var found struct {
			Content []struct{ Media struct{ Status string } }
		}
		err := app.call(t, "GET", "/v1/books", nil, &found)
		if err == nil && (len(found.Content) != 1 || found.Content[0].Media.Status != "READY") {
			err = fmt.Errorf("found %+v", found.Content)
		}
		return err
	})
	var made struct{ Key string }
	app.must(t, "POST", "/v2/users/me/api-keys", object{"comment": "Croft"}, &made)
	return made.Key
}

// setUpKavita makes the account and a library. Kavita looks through a new
// library by itself.
//
// Source, read 22 December 2026:
// https://github.com/Kareadita/Kavita/tree/4eac603f61e17a9813dd26f0b5bdd5f519a1bd52/Kavita.Server/Controllers
func setUpKavita(t *testing.T, address, folder string) string {
	t.Helper()
	app := service{url: address + "/api"}
	eventually(t, "Kavita to start", func() error { return app.call(t, "GET", "/admin/exists", nil, nil) })
	var session struct{ Token string }
	app.must(t, "POST", "/account/register", object{"username": rigUser, "password": rigPassword, "email": "rig@example.test"}, &session)
	app.header, app.login = "Authorization", "Bearer "+session.Token
	const books, epubs = 2, 2 // The kind of library, and of the files in it.
	app.must(t, "POST", "/library/create", object{
		"id": 0, "name": "Books", "type": books, "folders": []string{folder}, "fileGroupTypes": []int{epubs}, "excludePatterns": []string{},
		"includeInDashboard": true, "includeInSearch": true, "manageCollections": false, "manageReadingLists": false,
		"allowScrobbling": false, "allowMetadataMatching": false, "enableMetadata": true, "removePrefixForSortName": false,
		"inheritWebLinksFromFirstChapter": false, "defaultLanguage": "en",
	}, nil)
	eventually(t, "Kavita to find the book", func() error {
		var found struct{ Series []struct{ Name string } }
		err := app.call(t, "GET", "/search/search?queryString=Rig", nil, &found)
		if err == nil && len(found.Series) != 1 {
			err = fmt.Errorf("found %+v", found.Series)
		}
		return err
	})
	return ""
}

// setUpAudiobookshelf makes the account, a library and a key.
//
// Source, read 22 December 2026:
// https://github.com/advplyr/audiobookshelf/tree/b92e7516cdc9c865a2ba6d8b19b3042155ae3fda/server/controllers
func setUpAudiobookshelf(t *testing.T, address, folder string) string {
	t.Helper()
	app := service{url: address}
	eventually(t, "Audiobookshelf to start", func() error { return app.call(t, "GET", "/healthcheck", nil, nil) })
	app.must(t, "POST", "/init", object{"newRoot": object{"username": rigUser, "password": rigPassword}}, nil)
	var session struct {
		User struct{ ID, AccessToken string }
	}
	app.must(t, "POST", "/login", object{"username": rigUser, "password": rigPassword}, &session)
	app.header, app.login = "Authorization", "Bearer "+session.User.AccessToken

	var library struct{ ID string }
	app.must(t, "POST", "/api/libraries", object{"name": "Audiobooks", "folders": []object{{"fullPath": folder}}}, &library)
	app.must(t, "POST", "/api/libraries/"+library.ID+"/scan", nil, nil)
	eventually(t, "Audiobookshelf to find the book", func() error {
		var found struct{ Total int }
		err := app.call(t, "GET", "/api/libraries/"+library.ID+"/items", nil, &found)
		if err == nil && found.Total != 1 {
			err = fmt.Errorf("found %d books", found.Total)
		}
		return err
	})
	var made struct{ APIKey struct{ APIKey string } }
	app.must(t, "POST", "/api/api-keys", object{"name": "Croft", "userId": session.User.ID, "isActive": true}, &made)
	return made.APIKey.APIKey
}

// setUpBookOrbit makes the account, a library and a key. BookOrbit looks through a
// new library by itself.
//
// Source, read 22 December 2026:
// https://github.com/bookorbit/bookorbit/tree/c79c0a58346e229905ce894886e9cfe1333302fc/server/src/modules
func setUpBookOrbit(t *testing.T, address, folder string) string {
	t.Helper()
	app := service{url: address + "/api/v1"}
	eventually(t, "BookOrbit to start", func() error { return app.call(t, "GET", "/health", nil, nil) })
	// It lets nobody make the first account without the token from its settings.
	app.header, app.login = "X-Setup-Token", "rig-only-setup-token"
	var session struct{ AccessToken string }
	app.must(t, "POST", "/auth/setup", object{"username": rigUser, "name": "Rig", "email": "rig@example.test", "password": "Rig-only-1"}, &session)
	app.header, app.login = "Authorization", "Bearer "+session.AccessToken

	var library struct{ ID int }
	app.must(t, "POST", "/libraries", object{"name": "Ebooks", "icon": "book", "folders": []string{folder}}, &library)
	eventually(t, "BookOrbit to find the book", func() error {
		var found struct{ TotalBooks int }
		err := app.call(t, "GET", fmt.Sprintf("/libraries/%d/stats", library.ID), nil, &found)
		if err == nil && found.TotalBooks != 1 {
			err = fmt.Errorf("found %d books", found.TotalBooks)
		}
		return err
	})
	var made struct{ Token string }
	app.must(t, "POST", "/api-keys", object{"name": "Croft", "access": "read"}, &made)
	return made.Token
}

// setUpGrimmory makes the account and a library. Grimmory looks through a new
// library by itself. It has no key for Croft.
//
// Source, read 22 December 2026:
// https://github.com/grimmory-tools/grimmory/tree/ca36554e0ffebebcb684bf813bff83421983c004/backend/src/main/java/org/booklore/controller
func setUpGrimmory(t *testing.T, address, folder string) string {
	t.Helper()
	app := service{url: address + "/api/v1"}
	eventually(t, "Grimmory to start", func() error { return app.call(t, "GET", "/setup/status", nil, nil) })
	app.must(t, "POST", "/setup", object{"username": rigUser, "name": "Rig", "email": "rig@example.test", "password": rigPassword}, nil)
	var session struct{ AccessToken string }
	app.must(t, "POST", "/auth/login", object{"username": rigUser, "password": rigPassword}, &session)
	app.header, app.login = "Authorization", "Bearer "+session.AccessToken
	app.must(t, "POST", "/libraries", object{
		"name": "Shelf", "icon": "book", "iconType": "LUCIDE", "paths": []object{{"path": folder}},
		"metadataSource": "EMBEDDED", "organizationMode": "BOOK_PER_FILE",
	}, nil)
	eventually(t, "Grimmory to find the book", func() error {
		var found []struct{ ID int }
		err := app.call(t, "GET", "/books", nil, &found)
		if err == nil && len(found) != 1 {
			err = fmt.Errorf("found %d books", len(found))
		}
		return err
	})
	return ""
}

// setUpCalibreWebAutomated only waits. The app finds the library itself, and has
// an account from the start.
func setUpCalibreWebAutomated(t *testing.T, address, _ string) string {
	t.Helper()
	startsAt(t, "Calibre-Web Automated", address)
	return ""
}

// setUpCalibreWeb signs in with the password that everybody knows, and says where
// the library is.
//
// Source, read 22 December 2026:
// https://github.com/janeczku/calibre-web/blob/c9b2e581bca0dc0825241fdfc46221fd941d9d35/cps/admin.py
func setUpCalibreWeb(t *testing.T, address, folder string) string {
	t.Helper()
	startsAt(t, "Calibre-Web", address)
	cookies, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	browser := http.Client{Jar: cookies}
	visit := func(method, path string, form url.Values) string {
		req, err := http.NewRequestWithContext(t.Context(), method, address+path, strings.NewReader(form.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		res, err := browser.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		page, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != http.StatusOK {
			t.Fatalf("%s %s: %s %v", method, path, res.Status, err)
		}
		return string(page)
	}
	token := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`)
	for _, step := range []struct {
		path string
		form url.Values
	}{
		{"/login", url.Values{"username": {"admin"}, "password": {"admin123"}, "next": {"/"}}},
		{"/admin/dbconfig", url.Values{"config_calibre_dir": {folder}}},
	} {
		found := token.FindStringSubmatch(visit(http.MethodGet, step.path, nil))
		if found == nil {
			t.Fatalf("Calibre-Web has no form at %s", step.path)
		}
		step.form.Set("csrf_token", found[1])
		visit(http.MethodPost, step.path, step.form)
	}
	return ""
}

// startsAt waits until an app without an API shows its login page.
func startsAt(t *testing.T, name, address string) {
	t.Helper()
	eventually(t, name+" to start", func() error { return service{url: address}.call(t, "GET", "/login", nil, nil) })
}

// makeCalibreLibraries gives the apps that open a library of Calibre an empty one
// each. It is the one that Calibre-Web Automated brings along.
//
// Source, read 22 December 2026:
// https://github.com/crocodilestick/Calibre-Web-Automated/blob/3ce7bf80c8c66485eec7218c6b6c3fef8e6e6ba5/scripts/auto_library.py
func (s *stack) makeCalibreLibraries(t *testing.T, container, library string) {
	t.Helper()
	for _, a := range shelves {
		if a.calibre {
			folder := filepath.Join(library, a.folder)
			s.must(t, "mkdir", "-p", folder)
			s.must(t, "docker", "cp", container+":/app/calibre-web-automated/empty_library/metadata.db", folder+"/metadata.db")
		}
	}
}

// giveKey hands Croft a key, the way a person does.
func (s *stack) giveKey(t *testing.T, container, key string) {
	t.Helper()
	if key == "" {
		return
	}
	if out, err := s.terminal(key+"\n", "key", "--keys", s.keys, container); err != nil {
		t.Fatalf("croft key %s: %v\n%s", container, err, out)
	}
}

// noVPN is for a stack without one. The rig's Compose file wants a value.
var noVPN = vpn{"none", "none"}

// Each app opens its book. Then it stops, and later it loses its folder. Croft
// names that, and says nothing about films.
func TestBooksRead(t *testing.T) {
	apps, folders := []string{}, []string{"config/audiobookshelf-metadata", "downloads/books-to-add"}
	for _, a := range shelves {
		apps, folders = append(apps, a.id), append(folders, "config/"+a.id, "library/"+a.folder)
	}
	s := newStack(t, folders...)
	s.vpn = noVPN
	s.must(t, "go", "build", "-o", s.croft, "../cmd/croft")
	t.Cleanup(func() { s.stop(t) })
	s.setPassword(t)
	makeBooks(t, s.dir+"/library")
	s.compose(t, append([]string{"--profile", "books", "up", "--detach"}, apps...)...)
	s.makeCalibreLibraries(t, "rig-calibre-web-automated", s.dir+"/library")
	for _, a := range shelves {
		s.giveKey(t, "rig-"+a.id, a.setUp(t, a.rig, "/library/"+a.folder))
	}

	s.works(t, "at first") // Some images have a health test that takes a while.
	results, r, code := s.check(t)
	for _, one := range r.Results {
		if one.Status != "ok" {
			t.Errorf("%s is %s (%s), want ok", one.ID, one.Status, one.Say)
		}
	}
	for _, a := range shelves {
		id, want, _ := a.library()
		if got := results["rig-"+a.id+"/"+id].Say; got != want {
			t.Errorf("Croft says %q, want %q", got, want)
		}
	}
	if want := "Everything Croft checked is working. Croft found no media server, so it didn't test playback."; r.says() != want || code != 0 {
		t.Errorf("Croft says %q, with exit code %d, want %q", r.says(), code, want)
	}
	if t.Failed() {
		return
	}

	for _, a := range shelves {
		about, _, lost := a.library()
		// only checks that Croft reports one problem, and says it in one sentence.
		only := func(id, say string) error {
			results, r, code := s.check(t)
			got := map[string]string{}
			for _, one := range r.Results {
				if one.Status == "broken" {
					got[one.ID] = one.Say
				}
			}
			if want := map[string]string{id: say}; !maps.Equal(got, want) || strings.TrimSpace(r.says()) != say || code != 1 {
				return fmt.Errorf("Croft reports %q, says %q, with exit code %d, want %q", got, r.says(), code, want) //nolint:staticcheck // Croft is a name.
			}
			if books := results["rig-"+a.id+"/"+about]; books.ID != id && books.BlockedBy != id {
				return fmt.Errorf("%s is %s by %q, want it blocked by the problem", books.ID, books.Status, books.BlockedBy)
			}
			return nil
		}
		ok := t.Run(a.id, func(t *testing.T) {
			s.must(t, "docker", "stop", "rig-"+a.id)
			if err := only("rig-"+a.id+"/running", a.name+" stopped."); err != nil {
				t.Error(err)
			}
			s.fix(t, "rig-"+a.id+"/running")
			s.works(t, "after "+a.name+" stopped")

			if a.blind {
				return
			}
			folder := filepath.Join(s.dir, "library", a.folder)
			if a.calibre {
				s.must(t, "docker", "stop", "rig-"+a.id)
				s.must(t, "mv", folder, folder+"-gone")
				s.must(t, "mkdir", folder) // Docker starts no container without it.
				s.must(t, "docker", "start", "rig-"+a.id)
				eventually(t, "Croft to miss the library", func() error { return only("rig-"+a.id+"/"+about, lost) })
				s.must(t, "docker", "stop", "rig-"+a.id)
				s.must(t, "rm", "-r", folder)
				s.must(t, "mv", folder+"-gone", folder)
				s.must(t, "docker", "start", "rig-"+a.id)
			} else {
				s.must(t, "mv", folder, folder+"-gone")
				if err := only("rig-"+a.id+"/"+about, lost); err != nil {
					t.Error(err)
				}
				s.must(t, "mv", folder+"-gone", folder)
			}
			s.works(t, "after "+a.name+" lost its folder")
		})
		if !ok {
			return // The stack may still be broken, so the next result would mean nothing.
		}
	}

	// BookOrbit can't work without its database, and that is one problem.
	s.must(t, "docker", "stop", "rig-bookorbit-db")
	results, r, _ = s.check(t)
	if want := "PostgreSQL stopped."; strings.TrimSpace(r.says()) != want {
		t.Errorf("Croft says %q, want %q", r.says(), want)
	}
	for _, id := range []string{"answers", "database", "set-up", "library-folders"} {
		if got := results["rig-bookorbit/"+id]; got.BlockedBy != "rig-bookorbit-db/running" {
			t.Errorf("%s is %s by %q, want it blocked by the database", got.ID, got.Status, got.BlockedBy)
		}
	}
	s.fix(t, "rig-bookorbit-db/running")
	s.works(t, "after the database stopped")

	// Grimmory still says that it is up then. Croft doesn't know its database, and
	// can't tell what is wrong, so it must not say that all is well.
	s.must(t, "docker", "stop", "rig-grimmory-db")
	results, r, _ = s.check(t)
	if got := results["rig-grimmory/set-up"]; got.Status != "unknown" || strings.HasPrefix(r.says(), "Everything") {
		t.Errorf("Croft says %q, and that %s is %s (%s)", r.says(), got.ID, got.Status, got.Say)
	}
	s.must(t, "docker", "start", "rig-grimmory-db")
	s.works(t, "after Grimmory's database stopped")
}

// libraryName is what setUp calls the library: the name of its folder, with a capital.
func libraryName(a shelf) string { return strings.ToUpper(a.folder[:1]) + a.folder[1:] }

// olderBooks makes packs with older versions, and the file that tells Go to
// build with them. It returns that file.
func (s *stack) olderBooks(t *testing.T) string {
	t.Helper()
	replace := map[string]string{}
	for _, a := range shelves {
		if a.older[0] == "" {
			continue
		}
		file, err := filepath.Abs("../packs/" + a.id + "/pack.yaml")
		if err != nil {
			t.Fatal(err)
		}
		text, err := os.ReadFile(file) //nolint:gosec // It is one of our packs.
		if err != nil {
			t.Fatal(err)
		}
		older := regexp.MustCompile(`(?m)^  version: .*\n  digest: .*$`).ReplaceAll(text, []byte("  version: "+a.older[0]+"\n  digest: "+a.older[1]))
		if bytes.Equal(older, text) {
			t.Fatalf("the pack %s has no version to replace", a.id)
		}
		s.write(t, a.id+".yaml", string(older))
		replace[file] = s.dir + "/" + a.id + ".yaml"
	}
	overlay, err := json.Marshal(object{"Replace": replace})
	if err != nil {
		t.Fatal(err)
	}
	s.write(t, "books.json", string(overlay))
	return s.dir + "/books.json"
}

// Croft adds the apps to a stack that it built, updates them, and takes all of
// that back. What the apps know comes back with them.
func TestBooksReadSetup(t *testing.T) {
	s, home := building(t)
	s.vpn = noVPN
	adds := slices.DeleteFunc(slices.Clone(shelves), func(a shelf) bool { return a.built == "" })
	s.must(t, "go", "build", "-overlay", s.olderBooks(t), "-o", s.croft, "../cmd/croft")
	s.setPassword(t)
	s.setUp(t, home, "prowlarr", "")
	for _, a := range adds {
		if _, err := os.Stat(filepath.Join(home, "data/library", a.folder)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("nobody asked for %s, but its folder is there: %v", a.name, err)
		}
	}

	apps, answers, folders := "prowlarr", []string{"croft-prowlarr/answers"}, []string{}
	for _, a := range adds {
		about, _, _ := a.library()
		apps += ", " + a.id
		answers, folders = append(answers, "croft-"+a.id+"/answers"), append(folders, "croft-"+a.id+"/"+about)
	}
	out := s.setUp(t, home, apps, "")
	for _, a := range adds {
		if want := a.name + " at " + strings.Replace(a.built, "127.0.0.1", "localhost", 1) + " "; !strings.Contains(strings.Join(strings.Fields(out), " "), want) {
			t.Errorf("Croft doesn't say %q", want)
		}
	}
	s.expect(t, "the apps to answer", answers, nil)
	makeBooks(t, home+"/data/library")
	s.makeCalibreLibraries(t, "croft-calibre-web-automated", home+"/data/library")
	for _, a := range adds {
		s.giveKey(t, "croft-"+a.id, a.setUp(t, a.built, "/data/library/"+a.folder))
	}
	s.expect(t, "the apps to see their books", folders, nil)

	// Calibre-Web Automated takes a new book from one folder that Croft gave it to
	// the other.
	added := home + "/data/downloads/books-to-add/rig.epub"
	if err := os.WriteFile(added, epub(t), 0o644); err != nil { //nolint:gosec // The app runs as another user.
		t.Fatal(err)
	}
	eventually(t, "Calibre-Web Automated to take in the new book", func() error {
		found, err := filepath.Glob(home + "/data/library/books/Rig Author/Rig Book (*)/*.epub")
		if _, still := os.Stat(added); err == nil && (len(found) != 1 || !errors.Is(still, os.ErrNotExist)) {
			err = fmt.Errorf("its library has %q, and the new book: %v", found, still) //nolint:errorlint // It can be nil.
		}
		return err
	})

	s.must(t, "go", "build", "-o", s.croft, "../cmd/croft")
	runs := func(a shelf) string {
		out, err := s.command("docker", "inspect", "--format", "{{.Config.Image}}", "croft-"+a.id)
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return strings.TrimSpace(out)
	}
	for _, a := range adds {
		if a.older[0] == "" {
			continue
		}
		before := runs(a)
		if out, err := s.terminal(rigCroftPassword+"\n", "update", "croft-"+a.id); err != nil || runs(a) == before {
			t.Errorf("croft update croft-%s: %v, and it runs %s\n%s", a.id, err, runs(a), out)
		}
		s.expect(t, "the new "+a.name+" to see its books", folders, nil)
		if out, err := s.terminal(rigCroftPassword+"\n", "undo"); err != nil || runs(a) != before {
			t.Errorf("croft undo of the update: %v, and it runs %s\n%s", err, runs(a), out)
		}
		s.expect(t, "the old "+a.name+" to see its books", folders, nil)
	}

	if out, err := s.terminal(rigCroftPassword+"\n", "undo"); err != nil || !strings.Contains(out, "The stack is as it was.") {
		t.Errorf("croft undo of the new apps: %v\n%s", err, out)
	}
	s.expect(t, "the new apps to be gone", []string{"croft-prowlarr/answers"}, append(answers[1:], folders...))
	if _, err := os.Stat(home + "/data/library/audiobooks/Rig Author/Rig Book/silence.wav"); err != nil {
		t.Errorf("undo touched the books: %v", err)
	}
}
