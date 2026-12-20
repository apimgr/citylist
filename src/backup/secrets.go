package backup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

func sanitizedSecretsCopy(configDir, workingDir string) (string, error) {
	source := filepath.Join(configDir, "secrets.yml")
	info, err := os.Lstat(source)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("inspect secrets.yml for backup: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return "", errors.New("secrets.yml backup source must be a regular file")
	}
	contents, err := os.ReadFile(source)
	if err != nil {
		return "", fmt.Errorf("read secrets.yml for backup: %w", err)
	}
	sanitized := contents
	if strings.TrimSpace(string(contents)) != "" {
		var document yaml.Node
		if err := yaml.Unmarshal(contents, &document); err != nil {
			return "", fmt.Errorf("parse secrets.yml for backup: %w", err)
		}
		root := documentRoot(&document)
		for _, server := range mappingValues(root, "server") {
			blankMappingValues(server, "token")
			for _, backup := range mappingValues(server, "backup") {
				blankMappingValues(backup, "encryption_password")
			}
		}
		sanitized, err = yaml.Marshal(&document)
		if err != nil {
			return "", fmt.Errorf("encode sanitized secrets.yml backup: %w", err)
		}
	}
	target := filepath.Join(workingDir, "secrets.yml")
	if err := os.WriteFile(target, sanitized, 0600); err != nil {
		return "", fmt.Errorf("write sanitized secrets.yml backup: %w", err)
	}
	if err := os.Chtimes(target, info.ModTime(), info.ModTime()); err != nil {
		return "", fmt.Errorf("preserve sanitized secrets.yml timestamp: %w", err)
	}
	return target, nil
}

func documentRoot(document *yaml.Node) *yaml.Node {
	if document == nil || document.Kind != yaml.DocumentNode || len(document.Content) == 0 {
		return nil
	}
	return document.Content[0]
}

func mappingValues(mapping *yaml.Node, name string) []*yaml.Node {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return nil
	}
	var values []*yaml.Node
	for index := 0; index+1 < len(mapping.Content); index += 2 {
		if mapping.Content[index].Value == name {
			values = append(values, mapping.Content[index+1])
		}
	}
	return values
}

func blankMappingValues(mapping *yaml.Node, name string) {
	for _, value := range mappingValues(mapping, name) {
		value.Kind = yaml.ScalarNode
		value.Tag = "!!str"
		value.Value = ""
		value.Content = nil
		value.Alias = nil
	}
}
