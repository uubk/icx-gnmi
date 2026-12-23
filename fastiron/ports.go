package fastiron

import (
	"fmt"
	"strings"

	. "github.com/uubk/gnxi-kit/v2/cli/conf" //nolint:staticcheck // the grammar reads as a table with the constructors unqualified
)

// A port is unit/slot/port. A stack of ICX switches numbers far lower than
// portLimit; the bound keeps a port range small.
const (
	portParts = 3
	portLimit = 999
)

// The keywords FastIron puts before a port or a port range: it prints
// "ethe" in a VLAN and "ethernet" in a LAG, and accepts both.
var portKeywords = []string{"ethe", "ethernet"}

const portRangeWord = "to"

// Port is a stack port: unit/slot/port.
var Port = Numbered("port", `string { pattern '[0-9]{1,3}/[0-9]{1,3}/[0-9]{1,3}'; }`, portParts, portLimit)

// Ports prints a leaf-list as port ranges introduced by keyword.
func Ports(keyword string) Option {
	return Ranged(KeywordRanges{Parts: portParts, Limit: portLimit, Keywords: portKeywords, Print: keyword, To: portRangeWord})
}

// interfaceKinds are the interfaces Interface names, with the type of the
// word after the kind.
var interfaceKinds = map[string]*Type{
	"ethernet":   Port,
	"loopback":   Uint(1, 255),
	"management": Uint(1, 255),
	"tunnel":     Uint(1, 255),
	"ve":         Uint(1, 4095),
}

// Interface names an interface by its kind and number, "ve 10" or
// "ethernet 1/1/1".
var Interface = Phrase("interface-ref",
	`string { pattern '(ethernet [0-9]{1,3}/[0-9]{1,3}/[0-9]{1,3})|((loopback|management|tunnel|ve) [0-9]+)'; }`,
	2, func(w []string) (string, error) {
		id, ok := interfaceKinds[w[0]]
		if !ok {
			return "", fmt.Errorf("%q is not an interface", strings.Join(w, " "))
		}
		v, err := id.Canonical(w[1])
		if err != nil {
			return "", err
		}
		return w[0] + " " + v, nil
	})
