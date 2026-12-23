// Package sample draws values for the nodes of a grammar from
// configurations: the values a node holds there, then the other values of
// its type.
package sample

import (
	"slices"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

// Pool holds the values of configurations, by node and by type, in the
// order they were found.
type Pool struct {
	byNode map[*conf.Node][]string
	byType map[*conf.Type][]string
}

func NewPool() *Pool {
	return &Pool{byNode: map[*conf.Node][]string{}, byType: map[*conf.Type][]string{}}
}

// Harvest adds the values of tree, a tree of n.
func (p *Pool) Harvest(n *conf.Node, tree conf.Tree) {
	for _, c := range n.Children {
		switch v := tree[c.Name].(type) {
		case conf.Tree:
			p.Harvest(c, v)
		case []conf.Tree:
			for _, e := range v {
				p.Harvest(c, e)
			}
		case string:
			p.add(c, v)
		case []string:
			for _, one := range v {
				p.add(c, one)
			}
		}
	}
}

func (p *Pool) add(c *conf.Node, v string) {
	if !slices.Contains(p.byNode[c], v) {
		p.byNode[c] = append(p.byNode[c], v)
	}
	if !slices.Contains(p.byType[c.Type], v) {
		p.byType[c.Type] = append(p.byType[c.Type], v)
	}
}

// Seen is the values found at c.
func (p *Pool) Seen(c *conf.Node) []string { return p.byNode[c] }

// Values is the values for c: those found at c, then the others of its
// type.
func (p *Pool) Values(c *conf.Node) []string {
	out := slices.Clone(p.byNode[c])
	for _, v := range p.byType[c.Type] {
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}
