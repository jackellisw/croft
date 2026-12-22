//go:build rig

package rig

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"testing"
	"time"
)

const jellyfin = "http://127.0.0.1:18096"

// setUpJellyfin does what a person does on first start, waits for the films to
// appear, and returns an API key.
//
// Source, read 21 December 2026:
// https://github.com/jellyfin/jellyfin/tree/v12.4/Jellyfin.Api/Controllers
func setUpJellyfin(t *testing.T) string {
	t.Helper()
	login := `MediaBrowser Client="Rig", Device="Rig", DeviceId="rig", Version="1"`
	call := func(method, path string, body, into any) error {
		return callJellyfin(t, login, method, path, body, into)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	user := map[string]string{"Name": "rig", "Password": "rig-only"}

	// Jellyfin answers its first page before it is ready for this call.
	eventually(t, "Jellyfin to start", func() error {
		return call("POST", "/Startup/Configuration", map[string]string{"UICulture": "en-US", "MetadataCountryCode": "US", "PreferredMetadataLanguage": "en"}, nil)
	})
	must(call("GET", "/Startup/User", nil, nil))
	must(call("POST", "/Startup/User", user, nil))
	must(call("POST", "/Startup/Complete", nil, nil))

	var session struct{ AccessToken string }
	must(call("POST", "/Users/AuthenticateByName", map[string]string{"Username": user["Name"], "Pw": user["Password"]}, &session))
	login += fmt.Sprintf(`, Token="%s"`, session.AccessToken)

	library := url.Values{"name": {"Films"}, "collectionType": {"movies"}, "paths": {"/library"}, "refreshLibrary": {"false"}}
	must(call("POST", "/Library/VirtualFolders?"+library.Encode(), map[string]any{
		"LibraryOptions": map[string]any{"EnableInternetProviders": false},
	}, nil))
	// Jellyfin scans by itself on first start, and it drops refreshLibrary while
	// a scan runs. This call stops that scan and queues a new one.
	must(call("POST", "/Library/Refresh", nil, nil))
	must(call("POST", "/Auth/Keys?app=Croft", nil, nil))
	var keys struct {
		Items []struct{ AccessToken, AppName string }
	}
	must(call("GET", "/Auth/Keys", nil, &keys))

	eventually(t, "the films to appear", func() error {
		var found struct{ TotalRecordCount int }
		err := call("GET", "/Items?Recursive=true&IncludeItemTypes=Movie", nil, &found)
		if err == nil && found.TotalRecordCount != 2 {
			err = fmt.Errorf("found %d films", found.TotalRecordCount)
		}
		return err
	})
	for _, key := range keys.Items {
		if key.AppName == "Croft" {
			return key.AccessToken
		}
	}
	t.Fatal("Jellyfin didn't create an API key")
	return ""
}

func callJellyfin(t *testing.T, login, method, path string, body, into any) error {
	var data bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&data).Encode(body); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(t.Context(), method, jellyfin+path, &data)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", login)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	answer, err := io.ReadAll(res.Body)
	if err != nil {
		return err
	}
	if res.StatusCode >= 300 {
		return fmt.Errorf("%s %s: %s %.300s", method, path, res.Status, answer)
	}
	if into == nil {
		return nil
	}
	return json.Unmarshal(answer, into)
}

// eventually tries until it works, for up to two minutes.
func eventually(t *testing.T, what string, try func() error) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Minute)
	for {
		err := try()
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("gave up waiting for %s: %v", what, err)
		}
		time.Sleep(time.Second)
	}
}
