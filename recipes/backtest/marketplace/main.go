// Command marketplace writes the action.yml of lapilli-project/backtest-action,
// the repository that lists the backtest action on GitHub Marketplace, which
// lists only an action.yml at a repository's root. The file is a wrapper:
// the recipe's name, description, author, branding and inputs (but those it
// deprecates; each its description, required and default), and one step that runs recipes/backtest of this repository,
// pinned by the commit of a release's tag, with every input passed on.
//
//	go run ./recipes/backtest/marketplace VERSION COMMIT < recipes/backtest/action.yml > action.yml
//
// publish.sh, beside this file, does it for a release.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

const usage = "usage: marketplace VERSION COMMIT < recipes/backtest/action.yml > action.yml (VERSION such as v1.2.3, COMMIT a 40-digit hash)"

var (
	versionRe = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)
	commitRe  = regexp.MustCompile(`^[0-9a-f]{40}$`)
	nameRe    = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
)

func main() {
	if len(os.Args) != 3 || !versionRe.MatchString(os.Args[1]) || !commitRe.MatchString(os.Args[2]) {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	in, err := io.ReadAll(os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, "marketplace:", err)
		os.Exit(1)
	}
	out, err := generate(in, os.Args[1], os.Args[2])
	if err != nil {
		fmt.Fprintln(os.Stderr, "marketplace:", err)
		os.Exit(1)
	}
	if _, err := os.Stdout.Write(out); err != nil {
		fmt.Fprintln(os.Stderr, "marketplace:", err)
		os.Exit(1)
	}
}

// field returns the value of key in a mapping node, or nil.
func field(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// clone copies a node and what is under it, without its comments.
func clone(n *yaml.Node) *yaml.Node {
	c := *n
	c.HeadComment, c.LineComment, c.FootComment = "", "", ""
	c.Alias = nil
	c.Content = nil
	for _, k := range n.Content {
		c.Content = append(c.Content, clone(k))
	}
	return &c
}

func str(v string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v}
}

func mapping(kv ...*yaml.Node) *yaml.Node {
	return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: kv}
}

// generate returns the wrapper's action.yml for the recipe, release version
// and the commit its tag names.
func generate(recipe []byte, version, commit string) ([]byte, error) {
	if !versionRe.MatchString(version) {
		return nil, fmt.Errorf("version %q is not like v1.2.3", version)
	}
	if !commitRe.MatchString(commit) {
		return nil, fmt.Errorf("commit %q is not a 40-digit hash", commit)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(recipe, &doc); err != nil {
		return nil, fmt.Errorf("the recipe: %w", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("the recipe is not a mapping")
	}
	root := doc.Content[0]
	if field(root, "outputs") != nil {
		return nil, errors.New("the recipe has outputs, which the wrapper does not pass on")
	}
	if u := field(field(root, "runs"), "using"); u == nil || u.Value != "composite" {
		return nil, errors.New("the recipe's runs.using is not composite")
	}
	ins := field(root, "inputs")
	if ins == nil || ins.Kind != yaml.MappingNode {
		return nil, errors.New("the recipe has no inputs")
	}

	out := mapping()
	for _, k := range []string{"name", "description", "author", "branding"} {
		v := field(root, k)
		if v == nil {
			return nil, fmt.Errorf("the recipe has no %s", k)
		}
		out.Content = append(out.Content, str(k), clone(v))
	}

	kept := mapping()
	with := mapping()
	for i := 0; i+1 < len(ins.Content); i += 2 {
		name, in := ins.Content[i].Value, ins.Content[i+1]
		if !nameRe.MatchString(name) {
			return nil, fmt.Errorf("input name %q is not lowercase letters, digits and hyphens", name)
		}
		if field(in, "deprecationMessage") != nil {
			continue
		}
		spec := mapping()
		for _, k := range []string{"description", "required", "default"} {
			if v := field(in, k); v != nil {
				spec.Content = append(spec.Content, str(k), clone(v))
			}
		}
		kept.Content = append(kept.Content, str(name), spec)
		with.Content = append(with.Content, str(name), str("${{ inputs."+name+" }}"))
	}
	uses := str("lapilli-project/lapilli/recipes/backtest@" + commit)
	uses.LineComment = "# " + version
	step := mapping(str("uses"), uses, str("with"), with)
	runs := mapping(str("using"), str("composite"),
		str("steps"), &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: []*yaml.Node{step}})
	out.Content = append(out.Content, str("inputs"), kept, str("runs"), runs)

	var b bytes.Buffer
	header := []string{
		"Generated from Lapilli " + version + "'s recipes/backtest/action.yml by",
		"recipes/backtest/marketplace in lapilli-project/lapilli: do not edit it by hand.",
		"The code it runs is lapilli-project/lapilli's recipes/backtest, at the commit",
		"the tag " + version + " names. The documentation is",
		"https://github.com/lapilli-project/lapilli/blob/" + version + "/recipes/backtest/README.md",
	}
	for _, l := range header {
		b.WriteString("# " + l + "\n")
	}
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(out); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return []byte(strings.TrimRight(b.String(), "\n") + "\n"), nil
}
