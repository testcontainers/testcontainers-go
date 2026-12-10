package vmopt

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"sync"

	"github.com/testcontainers/testcontainers-go"
)

// ConfigSource selects one reader or host file to copy into a container.
type ConfigSource struct {
	name     string
	reader   io.Reader
	hostPath string
}

// NewConfigSource names the configuration for file validation errors.
func NewConfigSource(name string) ConfigSource {
	return ConfigSource{name: name}
}

// IsSet reports whether an option supplied a configuration.
func (s *ConfigSource) IsSet() bool {
	return s.reader != nil || s.hostPath != ""
}

// SetReader takes an independent reader from ConfigReader for this container.
func (s *ConfigSource) SetReader(read func() (io.Reader, error)) error {
	r, err := read()
	if err != nil {
		return err
	}
	s.reader = r
	s.hostPath = ""
	return nil
}

// SetFile selects a regular file on the host.
func (s *ConfigSource) SetFile(path string) error {
	if err := ValidateConfigFile(s.name+" file", path); err != nil {
		return err
	}
	s.hostPath = path
	s.reader = nil
	return nil
}

// Apply builds the container file for the selected source.
func (s *ConfigSource) Apply(dest string) testcontainers.ContainerFile {
	return testcontainers.ContainerFile{
		Reader:            s.reader,
		HostFilePath:      s.hostPath,
		ContainerFilePath: dest,
		FileMode:          0o644,
	}
}

// ConfigReader reads r on the first application of the option. Each successful
// application gets an independent reader, including concurrent container starts.
func ConfigReader(name string, r io.Reader) func() (io.Reader, error) {
	read := sync.OnceValues(func() ([]byte, error) {
		if r == nil {
			return nil, fmt.Errorf("%s reader must not be nil", name)
		}
		data, err := io.ReadAll(r)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", name, err)
		}
		return data, nil
	})
	return func() (io.Reader, error) {
		data, err := read()
		if err != nil {
			return nil, err
		}
		return bytes.NewReader(data), nil
	}
}

// ValidateConfigFile checks that path points to a regular file before Docker
// creates the container. A symlink to a regular file is valid.
func ValidateConfigFile(name, path string) error {
	if path == "" {
		return fmt.Errorf("%s path must not be empty", name)
	}
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if info.IsDir() {
		return fmt.Errorf("%s: %q is a directory", name, path)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s: %q is not a regular file", name, path)
	}
	return nil
}
