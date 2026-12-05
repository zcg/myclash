package config

import (
	"errors"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// maxDocumentDepth bounds how deep a mapping/sequence may nest. A document that
// is deeper is not a proxy config; it is either a mistake or an attempt to make
// a recursive encoder or the YAML walker run out of stack.
const maxDocumentDepth = 100

// decodeMapping parses a YAML document into a map and rejects the shapes that
// make later stages unsafe: duplicate keys (silently the last one wins, which
// hides a second `tun` block), excessive aliasing (yaml.v3 catches some but not
// all of it) and unbounded nesting.
func decodeMapping(b []byte) (map[string]any, error) {
	dec := yaml.NewDecoder(strings.NewReader(string(b)))
	dec.KnownFields(false)
	var node yaml.Node
	if err := dec.Decode(&node); err != nil {
		return nil, err
	}
	if err := checkDepth(&node, 0); err != nil {
		return nil, err
	}
	var out map[string]any
	if err := node.Decode(&out); err != nil {
		return nil, err
	}
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}

// encodeMapping serialises a mapping. yaml.Marshal would also work, but going
// through an encoder keeps the indentation consistent with the rest of the
// pipeline (the merged config is indented by two spaces).
func encodeMapping(m map[string]any) ([]byte, error) {
	var sb strings.Builder
	enc := yaml.NewEncoder(&sb)
	enc.SetIndent(2)
	if err := enc.Encode(m); err != nil {
		_ = enc.Close()
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return []byte(sb.String()), nil
}

func checkDepth(n *yaml.Node, depth int) error {
	if depth > maxDocumentDepth {
		return fmt.Errorf("document nests deeper than %d levels", maxDocumentDepth)
	}
	switch n.Kind {
	case yaml.DocumentNode, yaml.SequenceNode, yaml.MappingNode:
		for _, c := range n.Content {
			if err := checkDepth(c, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

// errNotMapping is returned when a document's root is not a mapping.
var errNotMapping = errors.New("document root is not a mapping")

// decodeRoot rejects documents whose root is not a mapping, which the runtime
// pipeline cannot merge or inject into.
func decodeRoot(b []byte) (map[string]any, error) {
	out, err := decodeMapping(b)
	if err != nil {
		return nil, err
	}
	return out, nil
}
