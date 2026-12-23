package change

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/jackellisw/croft/internal/engine"
)

// maxFile is more than any file that a pack gives an app.
const maxFile = 16 << 20

// fetch downloads a file that an app can't start its work without. It never
// replaces one, and it keeps nothing that isn't exactly the file that the pack names.
func (c Changer) fetch(ctx context.Context, step engine.Step) error {
	f := *step.File
	if _, err := os.Lstat(f.Path); err == nil {
		return nil
	}
	fail := func(err error) error {
		return refused{fmt.Errorf("croft couldn't get %s for %s: %w", f.What, step.Container, err)}
	}
	ctx, cancel := context.WithTimeout(ctx, settingTime)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.From, nil)
	if err != nil {
		return fail(err)
	}
	web := c.Web
	if web == nil {
		web = &http.Client{Timeout: time.Minute}
	}
	res, err := web.Do(req)
	if err != nil {
		return fail(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fail(fmt.Errorf("the site answered with HTTP status %d", res.StatusCode))
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxFile))
	if err != nil {
		return fail(err)
	}
	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != f.SHA256 {
		return fail(errors.New("it isn't the file that Croft knows"))
	}
	f.Text, f.Old, f.Settings = string(data), "", false
	return writeFile(f)
}
