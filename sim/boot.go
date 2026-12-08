package sim

import (
	"fmt"
	"strings"
	"time"
)

// What an ICX6430-C12 on 08.0.30u printed on its console for a "reload",
// and when, counted from the y that started it; and what it did with the
// keys typed meanwhile. The boot code took none of the Enter and Ctrl+U
// typed (it stops for b only). From "booting the kernel" on Enter was
// answered with a line end, until "Starting the FastIron."; every Enter
// from then on was kept, and answered once the console was online: the
// first woke the login, the next two were an empty name and password, and
// so on, each failed login with a log message.
const (
	bootDots     = 320
	bootDotsTime = 2 * time.Second
	goingOnline  = "System initialization completed...console going online."
	warmStart    = " System: Warm start "
	loginFailed  = "User login failure."
	loginFailLog = " Security: Console login by user %s failed  "
)

// bootStep is a text of the boot and when it comes; then starts the phase
// that takes the keys typed from then on.
type bootStep struct {
	at   time.Duration
	text string
	then phase
}

var bootSteps = []bootStep{
	{5600 * time.Millisecond, "\rThe system is g\rSent SIGTERM to all processes\r\n\rSent SIGKILL to\r\n", deaf},
	{6 * time.Second, "\r\n\r\n", deaf},
	{6600 * time.Millisecond, "Model ID: 0.0.0.0.0.1\r\n", deaf},
	{8200 * time.Millisecond, "\r\nEnter 'b' to stop at boot monitor:  1 \b\b\b 0 \r\n", deaf},
	{9200 * time.Millisecond, "bootdelay: ===\r\nBooting image from Primary\r\n", deaf},
	{18200 * time.Millisecond, "## Booting image at 00007fc0 ...\r\n   Created:      2020-04-23  17:58:34 UTC\r\n" +
		"   Data Size:    8563004 Bytes =  8.2 MB\r\n   Load Address: 00008000\r\n   Entry Point:  00008000\r\n   Verifying Checksum ... ", deaf},
	{19900 * time.Millisecond, "OK\r\nOK\r\n\r\nStarting kernel in BE mode ...\r\nUncompressing Image", deaf},
	{27400 * time.Millisecond, "", echoing},
	{27700 * time.Millisecond, "Config partition mounted.\r\n", echoing},
	{28200 * time.Millisecond, "Creating TUN device\r\n", echoing},
	{36600 * time.Millisecond, "Starting the FastIron.\r\nFIPS Disabled:PORT NOT DISABLED\r\nplatform type 48\r\nOS>Unable to set the kernel wall time \n", keeping},
	{38200 * time.Millisecond, "Starting Main Task .", keeping},
	{39500 * time.Millisecond, "CPSS DxCh Version: cpss3.4p1 release\r\n", keeping},
	{40400 * time.Millisecond, "Pre Parsing Config Data ...\r\n\r\n", keeping},
	{42900 * time.Millisecond, "Parsing Config Data ...\r\n", keeping},
}

// bootLogs are the log messages before the console is online, and
// bootTime when it is.
var bootLogs = []struct {
	at   time.Duration
	text string
}{
	{43500 * time.Millisecond, " NTP: The system clock is not synchronized and does not have a reference configured. "},
	{43500 * time.Millisecond, " NTP: The system clock is not synchronized to any time source. "},
	{45400 * time.Millisecond, " DHCPC: protocol disabled "},
}

const bootTime = 48500 * time.Millisecond

// uncompressed is the text that follows the dots of the kernel image.
const uncompressed = " done, booting the kernel.\n\r"

// bootText is all the boot prints, for a console that keeps no time.
func bootText() string {
	var b strings.Builder
	for _, s := range bootSteps {
		b.WriteString(s.text)
		if strings.HasSuffix(s.text, "Image") {
			b.WriteString(strings.Repeat(".", bootDots) + uncompressed)
		}
	}
	return b.String() + goingOnline + lineEnd
}

// framedLog is a log message as the console prints it: a line end, the
// message and a line end.
func (s *Switch) framedLog(text string) string {
	return lineEnd + s.logMessage(text) + lineEnd
}

// boot prints the boot on a paced console as the switch did, takes the
// keys typed as it did, and starts the storm once the console is online.
// It ends early when the line closes or the switch reloads again.
func (c *Console) boot(boots int64) {
	u, start := c.uart, time.Now()
	until := func(at time.Duration) bool {
		select {
		case <-time.After(time.Until(start.Add(at))):
			return c.boots.Load() == boots
		case <-u.done:
			return false
		}
	}
	u.enter(deaf)
	for _, s := range bootSteps {
		if !until(s.at) {
			return
		}
		u.enter(s.then)
		c.write(s.text)
		if strings.HasSuffix(s.text, "Image") {
			for range bootDots {
				c.write(".")
				time.Sleep(bootDotsTime/bootDots - u.pace)
			}
			c.write(uncompressed)
		}
	}
	for _, l := range bootLogs {
		if !until(l.at) {
			return
		}
		c.write(c.sw.framedLog(l.text))
	}
	if !until(bootTime) {
		return
	}
	c.write(goingOnline + "\r" + lineEnd + c.sw.framedLog(warmStart) + lineEnd + lineEnd)
	if c.sw.ConsolePassword != "" {
		c.write(pressEnter + lineEnd)
	}
	u.rage(storm(time.Now()))
	u.enter(online)
}

func (c *Console) write(text string) { _, _ = c.uart.Write([]byte(text)) }

// The ports of the storm, by the VLAN each is an untagged member of, and
// the uplink with its VLANs, as on the ICX6430-C12 that showed it.
const (
	uplink     = "1/3/1"
	uplinkVLAN = 4080
	rootBridge = "7000020000000001"
	timeServer = "192.0.2.123"
)

// storm is what the console prints unasked in the 70 seconds after it went
// online at t: the log messages of spanning tree and of the links, each
// framed in line ends, and the notices of the power supply and the PoE
// controller, some repeated by a log message. Lines of one time follow
// each other at the speed of the line.
func storm(t time.Time) []stormText {
	var out []stormText
	var at time.Duration
	log := func(format string, args ...any) {
		out = append(out, stormText{at: t.Add(at), text: fmt.Sprintf(format, args...)})
	}
	notice := func(text string) {
		out = append(out, stormText{at: t.Add(at), text: text + lineEnd, notice: true})
	}
	stp := func(vlan int, port, state, why string) {
		log(" STP: VLAN %d Port %s STP State -> %s (%s) ", vlan, port, state, why)
	}
	const rstp, expiry = "DOT1wTransition", "FwdDlyExpiry"
	up := func(vlan int, port string) {
		stp(vlan, port, "BLOCKING", rstp)
		log(" System: Interface ethernet %s, state up ", port)
	}
	forward := func(vlan int, port string) {
		stp(vlan, port, "LEARNING", rstp)
		stp(vlan, port, "FORWARDING", rstp)
	}
	powered := func(port string, mw int) {
		log(" System: PoE: Allocated power of %d mwatts on port %s. ", mw, port)
		notice("PoE: Power enabled on port " + port + ".")
		log(" System: PoE: Power enabled on port %s. ", port)
	}
	tagged := []int{1, 2, 3, 4, 5, 6, 7, 8}

	at = 2100 * time.Millisecond
	up(5, "1/1/7")
	up(5, "1/1/8")
	up(3, "1/1/10")
	at = 3100 * time.Millisecond
	notice(lineEnd + "Stack unit 1 PS 1, Internal Power supply detected and up.")
	notice(lineEnd + "Stack unit 1 PS 1, Internal Power supply detected and up.")
	notice("PoE: Stack unit 1 PS 1, Internal Power supply  with 68000 mwatts capacity is up")
	log(" System: Stack unit 1 POE  PS 1, Internal Power supply  with 68000 mwatts capacity is up  ")
	notice("PoE Info: Adding new 54V capacity of 68000 mW, total capacity is 68000, total free capacity is 68000")
	up(2, "1/1/2")
	up(8, "1/1/11")
	up(8, "1/1/12")
	at = 4800 * time.Millisecond
	forward(5, "1/1/7")
	forward(5, "1/1/8")
	at = 6500 * time.Millisecond
	forward(2, "1/1/2")
	at = 7100 * time.Millisecond
	forward(8, "1/1/11")
	forward(8, "1/1/12")
	at = 8100 * time.Millisecond
	for _, v := range tagged {
		stp(v, uplink, "BLOCKING", rstp)
	}
	stp(uplinkVLAN, uplink, "LISTENING", "MakeFwding")
	log(" System: Interface ethernet %s, state up ", uplink)
	log(" STP: VLAN 1 New RootPort: %s (RootSelection) ", uplink)
	forward(1, uplink)
	log(" STP: VLAN 1 Port %s Bridge TC Event (%s) ", uplink, rstp)
	log(" STP: VLAN 1 New RootBridge: %s RootPort: %s (BpduRcvd) ", rootBridge, uplink)
	at = 12500 * time.Millisecond
	for _, v := range tagged[1:] {
		forward(v, uplink)
	}
	at = 15400 * time.Millisecond
	notice("PoE Info: PoE module 1 of Unit 1 on ports 1/1/1 to 1/1/4 detected. Initializing....")
	notice("PoE Event Trace Log Buffer for 2000 log entries allocated")
	notice("PoE Event Trace Logging enabled...")
	at = 16600 * time.Millisecond
	stp(3, "1/1/10", "LEARNING", rstp)
	at = 21 * time.Second
	notice("PoE Info: PoE module 1 of Unit 1 initialization is done. ")
	at = 23200 * time.Millisecond
	stp(uplinkVLAN, uplink, "LEARNING", expiry)
	at = 23800 * time.Millisecond
	powered("1/1/1", 7000)
	at = 25400 * time.Millisecond
	stp(2, "1/1/1", "BLOCKING", rstp)
	stp(7, "1/1/1", "BLOCKING", rstp)
	log(" System: Interface ethernet 1/1/1, state up ")
	powered("1/1/3", 30000)
	at = 29500 * time.Millisecond
	forward(2, "1/1/1")
	at = 30 * time.Second
	forward(7, "1/1/1")
	at = 31600 * time.Millisecond
	stp(3, "1/1/10", "FORWARDING", rstp)
	log(" STP: VLAN 3 Port 1/1/10 Bridge TC Event (%s) ", rstp)
	at = 38200 * time.Millisecond
	stp(uplinkVLAN, uplink, "FORWARDING", expiry)
	log(" STP: VLAN %d Port %s Bridge TC Event (%s) ", uplinkVLAN, uplink, expiry)
	at = 42400 * time.Millisecond
	up(5, "1/1/3")
	at = 43100 * time.Millisecond
	stp(5, "1/1/3", "BLOCKING", "PortDown")
	stp(5, "1/1/3", "BLOCKING", rstp)
	stp(5, "1/1/3", "DISABLED", "PortDown")
	log(" System: Interface ethernet 1/1/3, state down ")
	at = 46200 * time.Millisecond
	up(5, "1/1/3")
	at = 50900 * time.Millisecond
	forward(5, "1/1/3")
	at = 63100 * time.Millisecond
	log(" Security: Time is updated by NTP server \"%s\" ", timeServer)
	at = 70100 * time.Millisecond
	log(" NTP: System clock is synchronized to %s. ", timeServer)
	return out
}
