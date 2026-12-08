package sim

import (
	"fmt"
	"slices"
	"strings"
)

// poe is "show inline power": the ports with "inline power", powering a
// device where they have a link. A switch without such ports prints
// nothing.
func (v operView) poe() string {
	var rows []string
	consumed, allocated := 0, 0
	for _, p := range v.ports {
		if !p.poe {
			continue
		}
		if p.up {
			consumed, allocated = consumed+2300, allocated+7000
			rows = append(rows, fmt.Sprintf("  %s\tOn \tOn          2300       7000  802.3af  Class 2     3  n/a", p.name))
		} else {
			rows = append(rows, fmt.Sprintf("  %s\tOn \tOff            0          0  n/a      n/a         3  n/a", p.name))
		}
	}
	if len(rows) == 0 {
		return ""
	}
	const rule = "--------------------------------------------------------------------------"
	head := []string{
		"",
		fmt.Sprintf("Power Capacity:    \tTotal is 68000 mWatts. Current Free is %d mWatts.", 68000-allocated),
		"",
		"Power Allocations: \tRequests Honored 4 times",
		"",
		"",
		" Port\tAdmin \tOper    ---Power(mWatts)---  PD Type  PD Class  Pri  Fault/",
		"     \tState \tState   Consumed  Allocated                          Error",
		rule,
	}
	tail := []string{rule, fmt.Sprintf(" Total\t      \t      %10d %10d", consumed, allocated), "", ""}
	return strings.Join(slices.Concat(head, rows, tail), "\n")
}

func (v operView) chassis() string {
	var b strings.Builder
	for _, u := range v.units() {
		fmt.Fprintf(&b, "The stack unit %s chassis info: \n\nPower supply 1 (AC - Regular) present, status ok\n\n", u)
		b.WriteString("Fan 1 ok, speed (auto): [[1]]<->2\n\nCPU Temperature Readings:\n\tCurrent temperature : 48.5 deg-C\n")
		b.WriteString("Sensor A Temperature Readings:\n\tCurrent temperature : 57.5 deg-C\n\tWarning level.......: 80.0 deg-C\n\tShutdown level......: 83.0 deg-C\n")
		fmt.Fprintf(&b, "Boot Prom MAC : %s\n", operMAC(0))
	}
	fmt.Fprintf(&b, "Management MAC: %s", operMAC(0))
	return b.String()
}

func (v operView) stack() string {
	lines := []string{
		"T=1d2h3m4.5: alone: standalone, D: dynamic cfg, S: static",
		"ID   Type          Role    Mac Address    Pri State   Comment                   ",
	}
	for i, u := range v.units() {
		role, pri, state := "standby", 0, "remote"
		if i == 0 {
			role, pri, state = "active", 128, "local"
		}
		lines = append(lines, fmt.Sprintf("%s  S %-13s %-7s %s %3d %-7s Ready", u, v.oper.Model, role, operMAC(i), pri, state))
	}
	return strings.Join(append(lines, "", "Current stack management MAC is "+operMAC(0)), "\n")
}

func (v operView) memory() string {
	var lines []string
	for _, u := range v.units() {
		lines = append(lines, "Stack unit "+u+":", "Total DRAM: 536870912 bytes",
			"  Dynamic memory: 450015232 bytes total, 346333184 bytes free, 23% used")
	}
	return strings.Join(lines, "\n")
}

func (v operView) media() string {
	var lines []string
	for _, p := range v.ports {
		lines = append(lines, "Port "+p.name+":  Type : 1G M-C (Gig-Copper) ")
	}
	return strings.Join(lines, "\n")
}
