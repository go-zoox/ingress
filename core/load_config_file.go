package core

import (
	"fmt"
	"os"

	"github.com/go-zoox/config"
	"gopkg.in/yaml.v3"
)

// LoadConfigFile loads an ingress YAML config into cfg.
//
// go-zoox/tag (used by go-zoox/config) cannot decode scalar sequence items into
// a []struct: auth.exclude_paths allows the shorthand `- /healthz`, which would
// panic inside the decoder. Rewrite those scalars into `- match: /healthz`
// before decoding, so both the shorthand and the explicit mapping are accepted.
func LoadConfigFile(cfg *Config, filePath string) error {
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return err
	}
	normalized, changed, err := normalizeConfigYAML(raw)
	if err != nil {
		return fmt.Errorf("normalize config yaml: %w", err)
	}
	if !changed {
		return config.Load(cfg, &config.LoadOptions{FilePath: filePath})
	}

	tmp, err := os.CreateTemp("", "ingress-config-*.yaml")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.Write(normalized); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}

	return config.Load(cfg, &config.LoadOptions{FilePath: tmpPath})
}

// normalizeConfigYAML rewrites scalar list entries that the config decoder cannot
// decode into []struct (auth.exclude_paths and compression.exclude_paths) into
// mapping nodes. It returns the original bytes when nothing needed rewriting.
func normalizeConfigYAML(raw []byte) ([]byte, bool, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, false, err
	}
	if len(doc.Content) == 0 {
		return raw, false, nil
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return raw, false, nil
	}

	changed := false
	// rules:
	if rules := mappingValue(root, "rules"); rules != nil && rules.Kind == yaml.SequenceNode {
		for _, rule := range rules.Content {
			changed = normalizeBackendAuthNode(mappingValue(rule, "backend"), &changed) || changed
			if paths := mappingValue(rule, "paths"); paths != nil && paths.Kind == yaml.SequenceNode {
				for _, p := range paths.Content {
					changed = normalizeBackendAuthNode(mappingValue(p, "backend"), &changed) || changed
				}
			}
		}
	}
	// fallback:
	changed = normalizeBackendAuthNode(mappingValue(root, "fallback"), &changed) || changed

	// compression.exclude_paths (global, rules[].compression, paths[].compression):
	changed = normalizeCompressionExcludePathsNode(mappingValue(root, "compression"), &changed) || changed
	if rules := mappingValue(root, "rules"); rules != nil && rules.Kind == yaml.SequenceNode {
		for _, r := range rules.Content {
			changed = normalizeCompressionExcludePathsNode(mappingValue(r, "compression"), &changed) || changed
			if paths := mappingValue(r, "paths"); paths != nil && paths.Kind == yaml.SequenceNode {
				for _, p := range paths.Content {
					changed = normalizeCompressionExcludePathsNode(mappingValue(p, "compression"), &changed) || changed
				}
			}
		}
	}

	if !changed {
		return raw, false, nil
	}
	out, err := yaml.Marshal(&doc)
	if err != nil {
		return nil, false, err
	}
	return out, true, nil
}

func normalizeBackendAuthNode(backend *yaml.Node, changed *bool) bool {
	if backend == nil {
		return false
	}
	service := mappingValue(backend, "service")
	if service == nil {
		return false
	}
	auth := mappingValue(service, "auth")
	if auth == nil {
		return false
	}
	paths := mappingValue(auth, "exclude_paths")
	if paths == nil || paths.Kind != yaml.SequenceNode {
		return false
	}
	for i, item := range paths.Content {
		if item.Kind != yaml.ScalarNode {
			continue
		}
		wrapped := &yaml.Node{
			Kind: yaml.MappingNode,
			Content: []*yaml.Node{
				{Kind: yaml.ScalarNode, Tag: "!!str", Value: "match"},
				{Kind: yaml.ScalarNode, Tag: "!!str", Value: item.Value},
			},
		}
		paths.Content[i] = wrapped
		*changed = true
	}
	return true
}

// normalizeCompressionExcludePathsNode rewrites scalar compression.exclude_paths
// entries (for example `- /assets/vendor/*`) into `- match: ...` mappings.
func normalizeCompressionExcludePathsNode(compression *yaml.Node, changed *bool) bool {
	if compression == nil {
		return false
	}
	paths := mappingValue(compression, "exclude_paths")
	if paths == nil || paths.Kind != yaml.SequenceNode {
		return false
	}
	for i, item := range paths.Content {
		if item.Kind != yaml.ScalarNode {
			continue
		}
		wrapped := &yaml.Node{
			Kind: yaml.MappingNode,
			Content: []*yaml.Node{
				{Kind: yaml.ScalarNode, Tag: "!!str", Value: "match"},
				{Kind: yaml.ScalarNode, Tag: "!!str", Value: item.Value},
			},
		}
		paths.Content[i] = wrapped
		*changed = true
	}
	return true
}

func mappingValue(node *yaml.Node, key string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Kind == yaml.ScalarNode && node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}
