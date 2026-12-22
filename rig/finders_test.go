//go:build rig

package rig

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"
)

// followAlbum adds one album to Lidarr, and asks Croft where it is. Lidarr looks
// it up at its own server for names, on the internet. Its makers let anyone share it.
//
// Sources, read 22 December 2026:
//
//	https://github.com/Lidarr/Lidarr/blob/da7b4dfb1a9e7e1d6625c2dbc3fff96971ab26bd/src/Lidarr.Api.V1/Albums/AlbumController.cs
//	https://github.com/Lidarr/Lidarr/blob/da7b4dfb1a9e7e1d6625c2dbc3fff96971ab26bd/src/Lidarr.Api.V1/Albums/AlbumLookupController.cs
func (s *stack) followAlbum(t *testing.T) {
	t.Helper()
	const title = "The Slip"
	var album object
	eventually(t, "Lidarr to look up an album", func() error {
		var found []object
		err := lidarr.call(t, "GET", "/album/lookup?term="+url.QueryEscape(title+" Nine Inch Nails"), nil, &found)
		for _, one := range found {
			if artist, ok := one["artist"].(object); ok && one["title"] == title && artist["artistName"] == "Nine Inch Nails" {
				album = one
				return nil
			}
		}
		return errors.Join(err, fmt.Errorf("it isn't among %d albums", len(found)))
	})
	artist := album["artist"].(object)
	artist["qualityProfileId"], artist["metadataProfileId"], artist["rootFolderPath"] = 3, 1, "/library/music"
	artist["monitored"], artist["addOptions"] = true, object{"monitor": "none"}
	album["monitored"], album["addOptions"] = true, object{"searchForNewAlbum": false}
	var added struct{ ID int }
	lidarr.must(t, "POST", "/album", album, &added)

	eventually(t, "Lidarr to know the tracks, and Croft to say that nothing was found", func() error {
		// Lidarr applies "none" to a new artist a moment later, and that can include this album.
		if err := lidarr.call(t, "PUT", "/album/monitor", object{"albumIds": []int{added.ID}, "monitored": true}, nil); err != nil {
			return err
		}
		says := s.trace(t, title)
		if !strings.HasPrefix(says, "Lidarr is looking for The Slip (") || !strings.HasSuffix(says, "), but hasn't found a download yet.") {
			return errors.New(says)
		}
		return nil
	})
	items, text := s.requests(t)
	if one := items["music "+title]; one.Health != "warning" || one.Line != "Nothing found yet" || !one.Waiting {
		t.Errorf("the page doesn't say that nothing was found: %s", text)
	}
	for name := range items {
		if strings.HasPrefix(name, "music ") && name != "music "+title {
			t.Errorf("the page has %q, which nobody wants", name)
		}
	}

	lidarr.must(t, "PUT", "/album/monitor", object{"albumIds": []int{added.ID}, "monitored": false}, nil)
	if says := s.trace(t, title); !strings.HasSuffix(says, "isn't looking for it, because it isn't monitored.") {
		t.Errorf("Croft says %q about an album that nobody wants", says)
	}
	if items, text := s.requests(t); items["music "+title].Title != "" {
		t.Errorf("the page has an album that nobody wants: %s", text)
	}
}

// followBook adds a book to Bindery by hand, and asks Croft where it is. No app
// has to look it up on the internet for that. Chaptarr has no such call, so this
// only checks that Croft can read its lists.
//
// Source, read 22 December 2026:
// https://github.com/vavallee/bindery/blob/eb9392980b8d61126219481ca8aa59e2d9c34b8d/docs/API.md
func (s *stack) followBook(t *testing.T) {
	t.Helper()
	const title, lazy = "A Story for the Rig", "LazyLibrarian"
	bindery.must(t, "POST", "/author/book/manual", object{"title": title, "authorName": "Rig Writer", "mediaType": "ebook", "searchOnAdd": false}, nil)
	want := "Bindery hasn't found a download for " + title + " yet. It searches by itself only if the author is monitored. Croft couldn't ask " + lazy + "."
	if says := s.trace(t, title); says != want {
		t.Errorf("Croft says %q, want %q", says, want)
	}
	// Croft can't look into LazyLibrarian, and says so. It has no trouble with the others.
	items, text := s.requestsBut(t, "Croft can't follow a book through "+lazy+" yet.")
	if one := items["book "+title]; one.Health != "warning" || one.Line != "Bindery isn't looking for it" || one.Added == "" {
		t.Errorf("the page doesn't say that the author isn't monitored: %s", text)
	}
}
