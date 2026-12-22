package docker

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Logs returns the last lines that a container wrote.
func (c *Client) Logs(ctx context.Context, id string, lines int) ([]string, error) {
	const most = 1 << 20
	query := url.Values{"stdout": {"1"}, "stderr": {"1"}, "timestamps": {"1"}, "tail": {strconv.Itoa(lines)}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker/containers/"+url.PathEscape(id)+"/logs?"+query.Encode(), nil)
	if err != nil {
		return nil, err
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, c.unreachable(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("docker answered %s when Croft asked for the logs", res.Status)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, most))
	if err != nil {
		return nil, err
	}
	text := strings.TrimRight(string(unframe(data)), "\n")
	if text == "" {
		return nil, nil
	}
	return strings.Split(text, "\n"), nil
}

// unframe takes out the headers that Docker puts before each piece of output.
// A container with a terminal has none.
// https://docs.docker.com/reference/api/engine/version/v1.51/#tag/Container/operation/ContainerAttach
func unframe(data []byte) []byte {
	var text []byte
	for rest := data; len(rest) > 0; {
		if len(rest) < 8 || rest[0] > 2 || !bytes.Equal(rest[1:4], []byte{0, 0, 0}) {
			if len(text) == 0 {
				return data
			}
			return text // The limit cut the last piece short.
		}
		size := min(int(binary.BigEndian.Uint32(rest[4:8])), len(rest)-8)
		text = append(text, rest[8:8+size]...)
		rest = rest[8+size:]
	}
	return text
}
