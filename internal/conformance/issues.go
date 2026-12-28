package conformance

import (
	"regexp"
	"slices"
)

// An item of KNOWN_ISSUES.md that a switch can confirm or refute carries a
// marker that names it: "<!-- conformance: name -->" at the end of its
// entry. issues says which checks answer each one; an item no check can
// answer has a reason instead.
var markerRE = regexp.MustCompile(`<!-- conformance: ([a-z0-9-]+) -->`)

type issue struct {
	name string
	// checks are patterns of check IDs, "*" standing for any text.
	checks []string
	// reason says why no check answers the item, or what is left out.
	reason string
}

var issues = []issue{
	{name: "print-order", checks: []string{"read/order", "node/*/order", "node/*/readback"}},
	{name: "ipv6-abbreviation", checks: []string{"known/ipv6-abbreviation"}},
	{name: "printed-values", checks: []string{"node/vlan/spanning-tree/rstp/readback", "node/interface/ethernet/speed-duplex/*"},
		reason: "the check types the values the lab fragment and the starting configuration hold; others of speed-duplex are not tried"},
	{name: "prompt", checks: []string{"known/login", "known/hostname-prompt", "known/console-login"}},
	{name: "echo", checks: []string{"known/long-line-echo"}},
	{name: "quiet", checks: []string{"known/unsolicited-output"}},
	{name: "enable", checks: []string{"known/login", "known/enable-wrong-password"}},
	{name: "output-classes", checks: []string{"known/exec-error", "known/rejected-block", "known/port-list-form", "node/*/output"}},
	{name: "exec-texts", checks: []string{"known/exec-error", "known/rejected-block", "known/write-memory"}},
	{name: "config-header", checks: []string{"read/framing-running", "read/framing-startup"}},
	{name: "sim-modes", checks: []string{"node/*/mode"}},
	{name: "mode-prompts", checks: []string{"node/*/mode"}},
	{name: "bgp-af-prompt", checks: []string{"node/router/bgp/address-family/*/mode", "node/router/bgp/vrf-address-family/*/mode"}},
	{name: "exec-exit", checks: []string{"known/exit-privileged", "known/console-logout"},
		reason: "that exit in user EXEC logs out is checked over the serial console only, where the session types it as it closes"},
	{name: "hostname-prompt", checks: []string{"known/hostname-prompt", "known/hostname-elsewhere", "node/hostname/*"}},
	{name: "reload-after", checks: []string{"known/reload-after", "known/reload-across-sessions", "known/reload-cancel-none", "known/reload-show",
		"known/reload-boots-saved"}},
	{name: "uptime", checks: []string{"known/uptime"}},
	{name: "ssh-algorithms", checks: []string{"known/ssh"}},
	{name: "duplicates", checks: []string{"node/*/duplicate", "node/*/change", "known/rejected-block", "known/absent-removal", "known/bang-line", "known/bang-in-block"}},
	{name: "vrf-forwarding", checks: []string{"known/vrf-forwarding-ve", "node/interface/ve/vrf/forwarding/*"}},
	{name: "reload-settings", checks: []string{"node/system-max/*", "known/stacking"}},
	{name: "rd-once", checks: []string{"node/vrf/rd/*"}},
	{name: "removal-lines", checks: []string{"node/*/accept", "node/*/readback"}},
	{name: "overwrites-manual", checks: []string{"node/router/bgp/local-as/change", "node/router/bgp/vrf-address-family/local-as/change", "node/username/duplicate"}},
	{name: "removal-forms", checks: []string{"node/*/accept", "node/*/readback"}},
	{name: "vlan-membership", checks: []string{"known/port-list-form", "node/vlan/tagged/*", "node/vlan/untagged/*"}},
	{name: "lag-ports", checks: []string{"node/lag/ports/*", "known/lag-primary-removal"}},
	{name: "bgp-cross-listing-manual", checks: []string{"known/bgp-cross-listing"}},
	{name: "success-notes", checks: []string{"node/*/output"}},
	{name: "stacking", checks: []string{"known/stacking"}},
	{name: "module-provisioning", checks: []string{"known/module-provisioning"}},
	{name: "fixed-blocks", checks: []string{"node/interface/ethernet/*", "node/interface/ve/*", "node/router/bgp/address-family/*"}},
	{name: "overwrites", checks: []string{"node/*/change"}},
	{name: "entry-values", checks: []string{"node/ip/route/distance/*", "node/aaa/authentication/*", "node/lag/*", "node/vrf/address-family/max-route/*"}},
	{name: "removal-scope", checks: []string{"node/router/bgp/vrf-address-family/neighbor/remote-as/readback", "node/lag/deploy/readback", "node/username/readback"}},
	{name: "unmanualled-removals", checks: []string{"node/ip/dhcp-client/disable/*", "node/global-stp/*"}},
	{name: "vlan-name", checks: []string{"node/vlan/name/*"},
		reason: "no command is known that might take the name off a VLAN, so none is tried"},
	{name: "secret-mask", checks: []string{"known/secret-mask-username", "known/secret-mask-key"}},
	{name: "bgp-cross-listing", checks: []string{"known/bgp-cross-listing", "known/bgp-cross-listing-one-family"}},
	{name: "removal-side-effects", checks: []string{"known/router-interface-removal", "known/no-vrf-side-effect"}},
	{name: "guessed-notes", checks: []string{"node/*/output"}},
	{name: "section-order", checks: []string{"read/order", "node/*/readback"}},
	{name: "free-text", checks: []string{"known/free-text"}},
	{name: "double-blanks", checks: []string{"node/interface/ethernet/dual-mode/*", "node/vlan/default-gateway/*"}},
	{name: "default-values", checks: []string{"known/default-*"}},
	{name: "manual-removals", checks: []string{"node/*/accept", "node/*/change"}},
	{name: "composed-configs", reason: "it is about test data of the repository, not about the switch"},
	{name: "flexible-auth", checks: []string{"node/authentication/*"},
		reason: "the older dot1x-enable syntax is not in the grammar and not tried"},
	{name: "auth-port-lists", checks: []string{"node/authentication/dot1x/ports/*", "node/authentication/mac-authentication/ports/*",
		"node/mstp/admin-edge-port/*", "node/lag/disable/*", "node/vlan/multicast/router-port/*"}},
	{name: "auth-interface-order", checks: []string{"node/interface/ethernet/authentication/*/readback", "node/interface/ethernet/dot1x/*/readback",
		"node/interface/ethernet/mac-authentication/*/readback", "node/interface/ethernet/use-radius-server/readback"}},
	{name: "aaa-services", checks: []string{"node/aaa/*"}},
	{name: "dhcp-snooping", checks: []string{"node/ip/dhcp-snooping/*", "node/ip/arp-inspection/*", "node/interface/ethernet/source-guard/*"},
		reason: "the checks do not configure 802.1X and DHCP snooping together"},
	{name: "radius-host", checks: []string{"node/radius-server/host/*"}},
	{name: "encrypted-keys", checks: []string{"known/secret-mask-key", "node/*/key/readback", "node/*/authentication-key/readback"}},
	{name: "ospf-source", checks: []string{"node/ospf/*", "node/ospfv3/*"}},
	{name: "ospf-area", checks: []string{"node/ospf/area/*"}},
	{name: "ospf-area-order", checks: []string{"node/interface/*/ip/ospf/area/*"}},
	{name: "ospf-vrf", checks: []string{"node/ospf-vrf/*", "node/ospfv3-vrf/*"}},
	{name: "ospf-md5", checks: []string{"node/interface/*/ip/ospf/md5-authentication/*"}},
	{name: "gre-tunnel", checks: []string{"node/interface/tunnel/*"}},
	{name: "vrf-forwarding-kinds", checks: []string{"known/vrf-forwarding-loopback", "known/vrf-forwarding-tunnel"}},
	{name: "management-dhcp", checks: []string{"node/interface/management/*"}},
	{name: "bandwidth-order", checks: []string{"node/interface/*/bandwidth/readback"}},
	{name: "access-group", checks: []string{"node/interface/*/ip/access-group/*", "node/interface/*/ipv6/traffic-filter/*",
		"node/interface/*/ip/helper-address/*"}},
	{name: "traffic-limits", checks: []string{"node/interface/ethernet/limit/*"}},
	{name: "vlan-snooping-mode", checks: []string{"node/vlan/multicast/mode/*"}},
	{name: "inline-power", checks: []string{"node/interface/ethernet/inline-power/*"}},
	{name: "stp-print", checks: []string{"node/spanning-tree/*", "node/mstp/*", "node/vlan/spanning-tree/*", "node/interface/ethernet/stp/*",
		"node/errdisable/*"}},
	{name: "port-security", checks: []string{"node/interface/ethernet/port-security/*", "node/port-security/*"}},
	{name: "dhcp-pool", checks: []string{"node/ip/dhcp-server/pool/*"}},
	{name: "acl-print", checks: []string{"node/access-list/*", "node/ip/access-list/*", "node/ipv6/access-list/*"}},
	{name: "unseen-blocks", checks: []string{"read/residue", "node/ip/access-list/*", "node/authentication/*", "node/interface/ethernet/port-security/*"}},
	{name: "acl-rule-text", checks: []string{"node/*/rule/readback"}},
	{name: "acl-order", checks: []string{"node/*/rule/*"}},
	{name: "management-lines", checks: []string{"node/clock/*", "node/logging/*", "node/ip/ssh/*", "node/snmp-server/*", "node/web-management/*",
		"node/ntp/*", "node/ip/dns/domain-list/*", "node/ip/default-gateway/*", "node/console-timeout/*", "node/jumbo/*"}},
	{name: "management-vrf", checks: []string{"node/management-vrf/*"}},
	{name: "snmp-community", checks: []string{"node/snmp-server/community/*"},
		reason: "a community the switch prints masked is excluded from the instances, so two of them are not tried"},
	{name: "snmpv3", checks: []string{"node/snmp-server/user/*", "node/snmp-server/group/*", "node/snmp-server/host/*", "node/snmp-server/enable-vlan/*"}},
	{name: "raguard", checks: []string{"node/ipv6/raguard/*", "node/interface/ethernet/raguard/*"}},
	{name: "webauth", checks: []string{"node/vlan/webauth/*"}},
	{name: "banner", checks: []string{"node/banner/*", "known/banner-*"}},
	{name: "syslog-text", checks: []string{"known/syslog-change"}},
	{name: "paging", checks: []string{"known/paging"}},
	{name: "running-config-end", checks: []string{"read/framing-running"}},
	{name: "console-login", checks: []string{"known/console-login", "known/login"}},
	{name: "console-states", checks: []string{"known/console-login"},
		reason: "the check tells what the console showed the first session; a console left in config mode, at a paged display or in the middle of a line is left so by hand before a run"},
	{name: "console-logout", checks: []string{"known/console-logout", "known/exit-privileged"}},
	{name: "console-output", checks: []string{"known/unsolicited-output"},
		reason: "the check lists what came between a prompt and the next line typed; with logging console the lines of /logging/console are excluded, so no log message is provoked"},
	{name: "console-line", checks: []string{"known/long-line-echo", "read/framing-running"},
		reason: "a line the console garbles fails the echo of any check; the time a command takes is in the transcripts"},
	{name: "ssh-client-keys", reason: "the suite changes no SSH credentials: a switch it runs on keeps the keys its operator logs in with"},
	{name: "ssh-host-keys", reason: "the suite changes no SSH credentials: removing a host key ends the SSH sessions of the switch"},
	{name: "console-reload", reason: "the suite never reloads the switch; icx-apply -reload does, and its -record keeps what the switch printed"},
}

// claims reports whether the check id is one of an item's: one of its
// patterns matches it.
func (i issue) claims(id string) bool {
	return slices.ContainsFunc(i.checks, func(p string) bool { return globMatch(p, id) })
}
