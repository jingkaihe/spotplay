package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/pelletier/go-toml/v2"
	"go.yaml.in/yaml/v3"
)

// SaveClientID updates only the on-disk settings, never the effective flag or
// environment values. Pass Settings.Path to update the file selected by Load.
func SaveClientID(path, id string) error {
	format, err := fileFormat(path)
	if err != nil {
		return err
	}
	if strings.TrimSpace(id) == "" || !utf8.ValidString(id) {
		return errors.New("client ID must be a non-empty UTF-8 string")
	}

	var data []byte
	mode := os.FileMode(0600)
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist): // Start with an empty document.
	case err != nil:
		return err
	case !info.Mode().IsRegular():
		return fmt.Errorf("cannot update %q: not a regular file", path)
	default:
		mode = info.Mode().Perm()
		data, err = os.ReadFile(path)
		if err != nil {
			return err
		}
	}

	if format == "toml" {
		data, err = updateTOML(data, id)
	} else {
		data, err = updateYAML(data, id)
	}
	if err != nil {
		// Codec errors may contain unrelated (and private) settings.
		return fmt.Errorf("cannot update %q; expected a valid %s settings document", path, strings.ToUpper(format))
	}
	return replaceFile(path, data, mode)
}

func updateTOML(data []byte, id string) ([]byte, error) {
	if !utf8.Valid(data) {
		return nil, errors.New("TOML must be UTF-8")
	}
	body, hasBOM := bytes.CutPrefix(data, []byte(utf8BOM))
	fields := make(map[string]any)
	if err := toml.Unmarshal(body, &fields); err != nil {
		return nil, err
	}
	// Viper treats keys case-insensitively. Don't leave a competing ID.
	replacing := false
	for key := range fields {
		if strings.EqualFold(key, "client-id") {
			replacing = true
			delete(fields, key)
		}
	}
	if !replacing {
		fields = make(map[string]any, 1)
	}
	fields["client-id"] = id
	encoded, err := toml.Marshal(fields)
	if err != nil {
		return nil, err
	}
	if !replacing {
		// Marshal terminates the assignment with a newline. Prepend it so the
		// ID is top-level even if the original document ends inside a table.
		encoded = append(encoded, body...)
	}
	if hasBOM {
		encoded = append([]byte(utf8BOM), encoded...)
	}
	return encoded, nil
}

func updateYAML(data []byte, id string) ([]byte, error) {
	var doc yaml.Node
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&doc); errors.Is(err, io.EOF) {
		return yaml.Marshal(map[string]string{"client-id": id})
	} else if err != nil {
		return nil, err
	}
	if err := decoder.Decode(&yaml.Node{}); err != io.EOF {
		return nil, errors.New("expected a single YAML document")
	}
	mapping := doc.Content[0]
	if mapping.Kind != yaml.MappingNode {
		return nil, errors.New("expected a YAML mapping")
	}
	// Validate the mapping, but edit its nodes to preserve unrelated YAML types,
	// aliases and keys rather than reconstructing them from Go values.
	var fields map[string]any
	if err := mapping.Decode(&fields); err != nil {
		return nil, err
	}
	value := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: id}
	found := false
	for i := 0; i < len(mapping.Content); i += 2 {
		key, old := mapping.Content[i], mapping.Content[i+1]
		var name string
		if err := key.Decode(&name); err != nil {
			return nil, err
		}
		if !strings.EqualFold(name, "client-id") {
			continue
		}
		if old.Anchor != "" || (old.Kind != yaml.ScalarNode && old.Kind != yaml.AliasNode) {
			return nil, errors.New("cannot replace a complex or anchored client ID")
		}
		mapping.Content[i+1] = value
		found = true
	}
	if !found {
		key := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "client-id"}
		mapping.Content = append(mapping.Content, key, value)
	}
	return yaml.Marshal(&doc)
}

// Stage the complete replacement in the same directory; failures before the
// final rename must leave the original untouched.
func replaceFile(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".spotplay-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(mode); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
