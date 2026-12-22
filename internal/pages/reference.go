package pages

import (
	"bytes"
	_ "embed" // It holds the reference numbers.
	"errors"
	"fmt"
	"io"

	"go.yaml.in/yaml/v4"
)

//go:embed reference.yaml
var referenceFile []byte

// A Reference is a machine that somebody ran the speed test on.
type Reference struct {
	Machine  string  `yaml:"machine"`
	StartMS  float64 `yaml:"start_ms"`
	SkipMS   float64 `yaml:"skip_ms"`
	Fetch    float64 `yaml:"fetch"`
	Measured string  `yaml:"measured"`
	How      string  `yaml:"how"`
}

// OwnReference is the reference that Croft comes with, or nil if there is none yet.
func OwnReference() (*Reference, error) { return ReadReference(referenceFile) }

// ReadReference reads a reference. It has every value, or none.
func ReadReference(data []byte) (*Reference, error) {
	var r Reference
	d := yaml.NewDecoder(bytes.NewReader(data))
	d.KnownFields(true)
	if err := d.Decode(&r); errors.Is(err, io.EOF) || err == nil && r == (Reference{}) {
		return nil, nil //nolint:nilnil // No reference is an ordinary answer.
	} else if err != nil {
		return nil, fmt.Errorf("the reference for the speed test: %w", err)
	}
	if r.Machine == "" || r.StartMS <= 0 || r.SkipMS <= 0 || r.Fetch <= 0 || r.Measured == "" || r.How == "" {
		return nil, errors.New("the reference for the speed test must have every value, or none")
	}
	return &r, nil
}
