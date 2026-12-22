//go:build rig

package rig

import (
	"bufio"
	"bytes"
	"encoding/xml"
	"fmt"
	"hash/crc32"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

// The rig is its own usenet provider. It has only what the rig posts to it, and
// nothing reaches a real one.
//
// Sources, read 22 December 2026:
//
//	https://www.rfc-editor.org/rfc/rfc3977 (the commands)
//	https://www.rfc-editor.org/rfc/rfc4643 (the login)
//	http://www.yenc.org/yenc-draft.1.3.txt (how an article holds a file)
const (
	newsPort     = ":18997"
	newsUser     = "rig"
	newsPassword = "rig-only-news" //nolint:gosec // It isn't a real secret.
	// articleSize is what people usually post.
	articleSize = 700_000
)

// A news server is a usenet provider with a few articles.
type news struct {
	mu       sync.Mutex
	articles map[string][]byte
	// dead means that it drops everyone who connects.
	dead bool
	open map[net.Conn]bool
	// served counts the articles that it gave away.
	served int
}

func serveNews(t *testing.T) *news {
	t.Helper()
	return serveNewsAt(t, newsPort)
}

func serveNewsAt(t *testing.T, port string) *news {
	t.Helper()
	n := &news{articles: map[string][]byte{}, open: map[net.Conn]bool{}}
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", port)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = listener.Close()
		n.drop(true)
	})
	go func() {
		for {
			c, err := listener.Accept()
			if err != nil {
				return
			}
			go n.serve(c)
		}
	}()
	return n
}

// drop makes the provider hang up on everyone, now and from now on, or stop doing that.
func (n *news) drop(dead bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.dead = dead
	for c := range n.open {
		if dead {
			_ = c.Close()
		}
	}
}

func (n *news) count() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.served
}

func (n *news) serve(c net.Conn) {
	defer func() { _ = c.Close() }()
	n.mu.Lock()
	if n.dead {
		n.mu.Unlock()
		return
	}
	n.open[c] = true
	n.mu.Unlock()
	defer func() {
		n.mu.Lock()
		delete(n.open, c)
		n.mu.Unlock()
	}()

	// A client can send several commands before it reads the first answer.
	in, out := bufio.NewReader(c), bufio.NewWriter(c)
	_, _ = out.WriteString("200 The rig's own provider\r\n")
	user, known := "", false
	for {
		if in.Buffered() == 0 && out.Flush() != nil {
			return
		}
		line, err := in.ReadString('\n')
		if err != nil {
			return
		}
		words := append(strings.Fields(line), "", "", "")
		switch command, id := strings.ToUpper(words[0]), strings.Trim(words[1], "<>"); command {
		case "QUIT":
			_, _ = out.WriteString("205 Bye\r\n")
			_ = out.Flush()
			return
		case "CAPABILITIES":
			_, _ = out.WriteString("101 Capabilities\r\nVERSION 2\r\nREADER\r\nAUTHINFO USER\r\n.\r\n")
		case "MODE":
			_, _ = out.WriteString("200 Hello\r\n")
		case "DATE":
			_, _ = out.WriteString("111 " + time.Now().UTC().Format("20060102150405") + "\r\n")
		case "AUTHINFO":
			switch {
			case strings.EqualFold(words[1], "USER"):
				user = words[2]
				_, _ = out.WriteString("381 Password, please\r\n")
			case user == newsUser && words[2] == newsPassword:
				known = true
				_, _ = out.WriteString("281 Welcome\r\n")
			default:
				_, _ = out.WriteString("481 Wrong name or password\r\n")
			}
		case "STAT", "HEAD", "BODY", "ARTICLE":
			if !known {
				_, _ = out.WriteString("480 Log in first\r\n")
				continue
			}
			n.send(out, command, id)
		default:
			_, _ = out.WriteString("500 Unknown command\r\n")
		}
	}
}

func (n *news) send(out *bufio.Writer, command, id string) {
	n.mu.Lock()
	body, ok := n.articles[id]
	if ok && (command == "BODY" || command == "ARTICLE") {
		n.served++
	}
	n.mu.Unlock()
	if !ok {
		_, _ = out.WriteString("430 No such article\r\n")
		return
	}
	code := map[string]int{"STAT": 223, "HEAD": 221, "BODY": 222, "ARTICLE": 220}[command]
	_, _ = fmt.Fprintf(out, "%d 0 <%s>\r\n", code, id)
	if command == "HEAD" || command == "ARTICLE" {
		_, _ = fmt.Fprintf(out, "Message-ID: <%s>\r\nFrom: rig <rig@news.rig>\r\nNewsgroups: rig.films\r\nSubject: rig\r\nDate: %s\r\n",
			id, time.Now().UTC().Format(time.RFC1123Z))
	}
	if command == "ARTICLE" {
		_, _ = out.WriteString("\r\n")
	}
	if command == "BODY" || command == "ARTICLE" {
		_, _ = out.Write(body)
	}
	if command != "STAT" {
		_, _ = out.WriteString(".\r\n")
	}
}

// post puts a file on the server, and returns the NZB that says where it is.
func (n *news) post(name string, file []byte) []byte {
	type segment struct {
		Bytes  int    `xml:"bytes,attr"`
		Number int    `xml:"number,attr"`
		ID     string `xml:",chardata"`
	}
	type nzbFile struct {
		Poster   string    `xml:"poster,attr"`
		Date     int64     `xml:"date,attr"`
		Subject  string    `xml:"subject,attr"`
		Groups   []string  `xml:"groups>group"`
		Segments []segment `xml:"segments>segment"`
	}
	total := (len(file) + articleSize - 1) / articleSize
	entry := nzbFile{
		Poster: "rig <rig@news.rig>", Date: time.Now().Add(-time.Hour).Unix(), Groups: []string{"rig.films"},
		Subject: fmt.Sprintf(`[1/1] - "%s" yEnc (1/%d) %d`, name, total, len(file)),
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	for part := range total {
		from := part * articleSize
		data := file[from:min(from+articleSize, len(file))]
		body := fmt.Appendf(nil, "=ybegin part=%d total=%d line=128 size=%d name=%s\r\n=ypart begin=%d end=%d\r\n", part+1, total, len(file), name, from+1, from+len(data))
		body = append(body, yEnc(data)...)
		body = fmt.Appendf(body, "=yend size=%d part=%d pcrc32=%08x\r\n", len(data), part+1, crc32.ChecksumIEEE(data))
		id := fmt.Sprintf("%s.%d@news.rig", name, part+1)
		n.articles[id] = body
		entry.Segments = append(entry.Segments, segment{Bytes: len(body), Number: part + 1, ID: id})
	}
	list, err := xml.Marshal(struct {
		XMLName xml.Name `xml:"http://www.newzbin.com/DTD/2003/nzb nzb"`
		File    nzbFile  `xml:"file"`
	}{File: entry})
	if err != nil {
		panic(err) // These types always encode.
	}
	return append([]byte(xml.Header), list...)
}

// yEnc writes bytes as the lines of an article.
func yEnc(data []byte) []byte {
	const width = 128
	var out bytes.Buffer
	column := 0
	for _, b := range data {
		b += 42
		if b == 0 || b == '\n' || b == '\r' || b == '=' {
			out.WriteByte('=')
			b += 64
			column++
		} else if b == '.' && column == 0 {
			out.WriteByte('.') // A line that starts with a dot gets a second one on the way.
		}
		out.WriteByte(b)
		if column++; column >= width {
			_, _ = io.WriteString(&out, "\r\n")
			column = 0
		}
	}
	if column > 0 {
		_, _ = io.WriteString(&out, "\r\n")
	}
	return out.Bytes()
}
