package sim

import (
	"fmt"
	"strings"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

// License is a licence of a unit.
type License struct {
	Unit             int
	Name, ID, Status string
}

// stackPorts is "show stack stack-ports", without the drawing of the stack
// above the table: per unit its two stack ports, the first up with its
// trunk, the second down.
func (v operView) stackPorts() string {
	stack, _ := v.tree["stack"].(conf.Tree)
	units, _ := stack["unit"].([]conf.Tree)
	lines := []string{"", "U#  Stack-port1                                  Stack-port2            "}
	for _, u := range units {
		ports, _ := u["stack-port"].([]string)
		if len(ports) == 0 {
			continue
		}
		first, up := ports[0], ports[0]
		if trunk, ok := u["stack-trunk"].(conf.Tree); ok && trunk["from"] == ports[0] {
			first, up = fmt.Sprintf("%s-%s", trunk["from"], trunk["to"]), fmt.Sprintf("%s, %s", trunk["from"], trunk["to"])
		}
		second := "none"
		if len(ports) > 1 {
			second = "dn (" + ports[1] + ")"
		}
		lines = append(lines, fmt.Sprintf("%-3s %-44s %-23s", fmt.Sprint(u["id"]), "up ("+first+")", second), "    up ports: "+up, "")
	}
	return strings.Join(lines, "\n")
}

// flash is "show flash".
func (v operView) flash() string {
	var lines []string
	for _, u := range v.units() {
		lines = append(lines, "Stack unit "+u+":",
			"  Compressed Pri Code size = 10545591, Version:08.0.30uT7f3 (FCXR08030u.bin)",
			"  Compressed Sec Code size = 10538092, Version:08.0.30rT7f3 (FCXR08030r.bin)",
			"  Compressed Boot-Monitor Image size = 370695, Version:10.1.00T7f5",
			"  Code Flash Free Space = 43384832")
	}
	return strings.Join(lines, "\n")
}

const bootPreference = "Boot system preference(Configured):\n\tUse Default\n\nBoot system preference(Default):\n\tBoot system flash primary\n\tBoot system flash secondary"

// licenses is "show license".
func (v operView) licenses() string {
	lines := []string{"Index    Lic Mode        Lic Name               Lid/Serial No  Lic Type    Status     Lic Period    Lic Capacity      "}
	unit, index := 0, 0
	for _, l := range v.oper.Licenses {
		if l.Unit != unit {
			unit, index = l.Unit, 0
			lines = append(lines, fmt.Sprintf("Stack unit %d:", unit))
		}
		index++
		lines = append(lines, fmt.Sprintf("%-8d %-15s %-22s %-14s %-11s %-10s %s \t%d ", index, "Node Lock", l.Name, l.ID, "Normal", l.Status, "Unlimited", 1))
	}
	return strings.Join(lines, "\n")
}

// ntp is "show ntp associations": the servers of the configuration, the
// first of them the one the clock follows.
func (v operView) ntp() string {
	ntp, _ := v.tree["ntp"].(conf.Tree)
	servers, _ := ntp["server"].([]conf.Tree)
	lines := []string{"   address         ref clock      st  when  poll reach  delay   offset  disp"}
	for i, s := range servers {
		mark := "+"
		if i == 0 {
			mark = "*"
		}
		lines = append(lines, fmt.Sprintf("%s~%-15s %-14s %3d %5d %5d %5s %6s %8s %6s", mark, fmt.Sprint(s["address"]), "PPS", 1, 10+i, 64, "377", "1.000", "0.0100", "2.000"))
	}
	return strings.Join(append(lines, "* synced, # selected, + candidate, - outlayer, x falseticker, ~ configured"), "\n")
}

// who is "show who": a console per unit, and the one SSH session that
// asks.
func (v operView) who() string {
	closed := func(from, to int) string {
		var b strings.Builder
		for i := from; i <= to; i++ {
			fmt.Fprintf(&b, " %d\tclosed\n", i)
		}
		return b.String()
	}
	var b strings.Builder
	b.WriteString("Console connections (by unit number):\n")
	for _, u := range v.units() {
		fmt.Fprintf(&b, " %s\testablished, privilege super-user\n\t1 day(s) 2 hour(s) 3 minute(s) 4 second(s) in idle\n", u)
	}
	b.WriteString("Telnet server status: Disabled\nTelnet connections (inbound):\n" + closed(1, 5))
	b.WriteString("Telnet connections (outbound):\n" + closed(6, 10))
	b.WriteString("SSH server status: Enabled\nSSH copy-received-cos status: Disabled\nSSH connections:\nSSH connections (inbound):\n")
	b.WriteString(" 1\testablished, client ip address 192.0.2.250, server hostkey RSA, user is admin, privilege super-user\n" +
		"\tusing vrf default-vrf.\n\tyou are connecting to this session\n" + closed(2, 5))
	b.WriteString("SSH connection (outbound):\n" + closed(6, 10))
	return strings.TrimSuffix(b.String(), "\n")
}
