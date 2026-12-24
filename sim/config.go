package sim

import (
	"errors"
	"strings"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

// config runs a line in config mode. Without a grammar the switch takes
// every line it has no rule for.
func (c *conn) config(cmd string) error {
	if known, err := c.bootCommand(cmd); known || err != nil {
		return err
	}
	if known, err := c.keyCommand(cmd); known || err != nil {
		return err
	}
	switch {
	case cmd == cmdEnd, cmd == cmdExit && c.mode == modeConfig:
		c.mode = ""
	case cmd == cmdWriteMemory:
		return c.save()
	case c.cursor != nil:
		return c.apply(cmd)
	case cmd == cmdExit:
		c.mode = modeConfig
	default:
		if m, ok := subMode(cmd); ok {
			c.mode = m
		}
	}
	return nil
}

// apply runs a line on the applied configuration.
func (c *conn) apply(cmd string) error {
	if text, ok := c.sw.Deviate.Refuse[cmd]; ok {
		return c.print(text)
	}
	if as, ok := c.sw.Deviate.Alias[cmd]; ok {
		cmd = as
	}
	c.sw.mu.Lock()
	effect, err := c.cursor.Line(cmd)
	c.sw.printed = false
	for line, as := range c.sw.Deviate.After[cmd] {
		if c.sw.reprinted == nil {
			c.sw.reprinted = map[string]string{}
		}
		c.sw.reprinted[line] = as
	}
	prev := c.mode
	c.mode = modeConfig
	node, tree := c.cursor.Block()
	if node != nil {
		c.mode = blockMode(c.cursor.Mode(), node, tree)
		if node.Prompt == "" && node.Kind == conf.KContainer {
			c.mode = nestedMode(prev, node, c.mode)
		}
	}
	note := ""
	// The switch asks for a text whatever Notes says: it is how a session
	// knows that the switch waits for the text.
	if printNote := effect.Note().Print; printNote != nil && (c.sw.Notes || effect.Opens) {
		note = printNote(cmd, effect.NoteBlock(tree))
	}
	c.sw.mu.Unlock()
	var printed *conf.PrintedError
	switch {
	case errors.Is(err, conf.ErrNoCommand):
		return c.print(invalidInput + cmd + "\n" + typeHelp)
	case errors.As(err, &printed):
		return c.print(printed.Text)
	case err != nil:
		return c.print(errorPrefix + err.Error())
	case effect.Cleared:
		return c.print(clearedWarning)
	}
	return c.print(note)
}

// blockMode names the mode of a block: as the switch without a grammar
// does (subMode) where the grammar's name holds a word it does not know,
// else as the grammar does (named), with the speed of a 1G port for that
// word, or else by the node and its keys.
func blockMode(named string, node *conf.Node, tree conf.Tree) string {
	line, known := node.Line(tree, nil, false)
	sub, ok := subMode(line)
	switch {
	case known && ok && (named == "" || strings.Contains(named, "*")):
		return sub
	case named != "":
		return strings.ReplaceAll(named, "*", portSpeed)
	}
	mode := modeConfig + "-" + node.Name
	for _, k := range node.Keys {
		v, _ := tree[k].(string)
		mode += "-" + v
	}
	return mode
}

// nestedMode names the mode of a block without keys of its own inside a
// port, as the ICX6430 names "port security" there: after the port's
// ("config-port-security-e1000-1/1/4"). Outside a port it is mode.
func nestedMode(prev string, node *conf.Node, mode string) string {
	own := modeConfig + "-" + node.Name + "-"
	switch {
	case strings.HasPrefix(prev, own):
		return prev
	case strings.HasPrefix(prev, portModePrefix):
		return own + strings.TrimPrefix(prev, portModePrefix)
	}
	return mode
}

// rules are the rules the switch reads its configuration by: Grammar with
// the deviations applied, for the kind of image it runs. Called with mu
// held.
func (s *Switch) rules() *conf.Node {
	model := s.Deviate.apply(s.Grammar)
	if s.Image != conf.AnyImage {
		model = model.On(s.Image)
	}
	return model
}

// config is the applied configuration.
func (s *Switch) config() *conf.Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfg == nil {
		s.model = s.rules()
		tree, _ := conf.Parse(s.model, s.RunningConfig)
		s.cfg = conf.NewConfig(s.model, tree)
		s.initial = s.Deviate.print(s.cfg.Text(), nil)
	}
	return s.cfg
}

// portModePrefix starts the mode of a port, portSpeed names the speed of
// a 1G port in it, as the ICX6430 does.
const (
	portModePrefix = "config-if-"
	portSpeed      = "1000"
)

// subMode returns the mode a config command enters, if it enters one.
func subMode(cmd string) (string, bool) {
	f := strings.Fields(cmd)
	switch {
	case len(f) == 3 && f[0] == "interface" && f[1] == "ve":
		return "config-vif-" + f[2], true
	case len(f) == 3 && f[0] == "interface" && (f[1] == "ethernet" || f[1] == "ethe"):
		return portModePrefix + "e" + portSpeed + "-" + f[2], true
	case len(f) >= 2 && f[0] == "vlan":
		return "config-vlan-" + f[1], true
	// The ICX6430 names the mode of a named IPv4 access list by its type.
	case len(f) == 4 && f[0] == "ip" && f[1] == "access-list" && f[2] == "extended":
		return "config-ext-nacl", true
	case len(f) == 4 && f[0] == "ip" && f[1] == "access-list" && f[2] == "standard":
		return "config-std-nacl", true
	}
	return "", false
}

// record notes a line typed in config mode.
func (c *conn) record(line string) {
	c.sw.mu.Lock()
	c.sw.lines = append(c.sw.lines, Line{Mode: c.mode, Text: line})
	c.sw.mu.Unlock()
}

// inText reports whether the lines typed are those of a text of several
// lines, up to the one that ends with its delimiter.
func (c *conn) inText() bool { return c.cursor != nil && c.cursor.InText() }

// textLine takes a line of a text as typed, blanks included.
func (c *conn) textLine(line string) error {
	c.record(line)
	return c.apply(line)
}
