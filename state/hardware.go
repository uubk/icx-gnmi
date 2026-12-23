package state

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/session"
)

const (
	showVersion    = "show version"
	showStack      = "show stack"
	showStackPorts = "show stack stack-ports"
	showChassis    = "show chassis"
	showMemory     = "show memory"
	showCPU        = "show cpu"
	showMedia      = "show media"
	showFlash      = "show flash"
	showBoot       = "show boot-preference"
	showLicense    = "show license"
)

const (
	nodeUnit        = "unit"
	nodeModule      = "module"
	nodePowerSupply = "power-supply"
	nodeFan         = "fan"
	nodeTemperature = "temperature"
	nodeMemory      = "memory"
	nodeCPU         = "cpu"
	nodeMedia       = "media"
	nodeStackPort   = "stack-port"
	nodeImage       = "image-file"
	nodeLicense     = "license"
	leafID          = "id"
	leafUpPorts     = "stack-up-port"
	leafFlashFree   = "flash-free"
	leafBoot        = "boot-preference"
)

var hardwareModule, hardwareRoot = module("hardware",
	"The units of a FastIron switch or stack, their power supplies, fans, temperatures and memory, the load of the processor and the media of the ports, as the switch reports them.",
	leaf("model", str),
	leaf("started", str, "When the system started, as the switch prints it"),
	leafList(leafBoot, str, "Where the system boots from, in the order in effect, like flash primary"),
	container(nodeCPU, join([]any{"How busy the processor was over the last seconds, in percent"},
		leaves(percent, "busy-1-sec", "busy-5-sec", "busy-60-sec", "busy-300-sec"))...),
	list(nodeUnit, leafID, "The units of the stack; one for a switch alone",
		leaf(leafID, uint32T),
		leaf("model", str),
		leaf("role", str, "active, standby, member or standalone"),
		leaf("state", str, "local, remote or reserve"),
		leaf("configuration", str, "static or dynamic"),
		leaf("priority", uint32T),
		leaf("mac", macT),
		leaf("comment", str),
		leaf("image", str, "The label of the software the unit runs"),
		leaf("version", str),
		leaf("serial", str),
		leaf("uptime", uint32T, "Seconds since the unit started"),
		container(nodeMemory,
			leaf("total", gauge64, "Bytes of memory"),
			leaf("dynamic-total", gauge64, "Bytes of dynamic memory"),
			leaf("dynamic-free", gauge64, "Bytes of dynamic memory that are free"),
			leaf("used", percent, "Dynamic memory in use, in percent"),
		),
		list(nodeModule, "slot", "The modules of the unit",
			leaf("slot", uint32T),
			leaf("description", str)),
		list(nodePowerSupply, leafID, "Power supplies",
			leaf(leafID, uint32T),
			leaf("status", str, "ok, failed, or as printed; absent for one that is not present"),
			leaf("type", str)),
		list(nodeFan, leafID, "Fans",
			leaf(leafID, uint32T),
			leaf("status", str, "ok, failed, or as printed"),
			leaf("speed", uint32T, "The speed level the fan runs at")),
		list(nodeTemperature, "sensor", "Temperature sensors, in degrees Celsius",
			leaf("sensor", str),
			leaf("current", degrees),
			leaf("warning", degrees, "The level of a warning"),
			leaf("shutdown", degrees, "The level at which the unit shuts down")),
		list(nodeStackPort, leafID, "The stack ports of the unit",
			leaf(leafID, uint32T),
			leaf("state", str, "up or down"),
			leaf("ports", str, "The port, or the first and last port of its trunk, as printed")),
		leafList(leafUpPorts, str, "The stacking ports that are up"),
		list(nodeImage, leafName, "The software in the flash memory: primary, secondary, boot-monitor",
			leaf(leafName, str),
			leaf("size", gauge64, "Bytes"),
			leaf("version", str),
			leaf("file", str, "The name of the file the image was copied from")),
		leaf(leafFlashFree, gauge64, "Bytes of the flash memory that are free"),
		list(nodeLicense, "index", "Licences of the unit",
			leaf("index", uint32T),
			leaf("mode", str),
			leaf(leafName, str),
			leaf("lid", str, "The licence id or serial number the licence is for"),
			leaf("type", str),
			leaf("status", str, "Active or Invalid, as printed"),
			leaf("period", str),
			leaf("capacity", uint32T)),
	),
	list(nodeMedia, "port", "What stands in each port",
		leaf("port", str),
		leaf("type", str, "The medium as the switch prints it; EMPTY for none")),
)

func hardware() Area {
	return Area{Name: "hardware", Schema: hardwareModule, Every: 5 * time.Minute, Read: readHardware}
}

// hardwareReader builds the tree of the hardware.
type hardwareReader struct {
	builder
	tree  conf.Tree
	units []conf.Tree
}

// unit returns the unit id, new when the tree has none yet.
func (r *hardwareReader) unit(id string) conf.Tree {
	if u := entry(r.units, leafID, id); u != nil {
		return u
	}
	u := conf.Tree{leafID: id}
	r.units = append(r.units, u)
	return u
}

// readHardware asks each command; one the switch does not know, as "show
// stack" on a switch that cannot stack, leaves its part out.
func readHardware(ctx context.Context, q Shower, _ conf.Tree) (conf.Tree, []string, error) {
	r := &hardwareReader{tree: conf.Tree{}}
	err := r.parts(ctx, q,
		part{showVersion, r.version}, part{showStack, r.stack}, part{showStackPorts, r.stackPorts},
		part{showChassis, r.chassis}, part{showMemory, r.memory}, part{showCPU, r.cpu}, part{showMedia, r.media},
		part{showFlash, r.flash}, part{showBoot, r.boot}, part{showLicense, r.licenses})
	if err != nil {
		return nil, nil, err
	}
	if len(r.units) > 0 {
		r.tree[nodeUnit] = r.units
	}
	return r.tree, r.skipped, nil
}

var (
	versionUnit    = regexp.MustCompile(`^\s*UNIT ([0-9]+): compiled on .* labeled as (\S+)`)
	versionSW      = regexp.MustCompile(`^\s*SW: Version (\S+)`)
	versionHW      = regexp.MustCompile(`^\s*HW: (?:Stackable )?(\S.*)$`)
	versionModule  = regexp.MustCompile(`^UNIT ([0-9]+): SL ([0-9]+): (.+)$`)
	versionSerial  = regexp.MustCompile(`^\s*Serial\s+#:\s*(\S+)`)
	versionUptime  = regexp.MustCompile(`^STACKID ([0-9]+)\s+system uptime is (.+)$`)
	versionStarted = regexp.MustCompile(`^The system started at (.+)$`)
)

// version reads "show version" of an ICX6430 and an ICX6610 stack on
// 08.0.30u: per unit its image and version, then its modules with the
// serial number below the first, and its uptime.
func (r *hardwareReader) version(text string) {
	s := hardwareRoot.Child(nodeUnit)
	var image, module conf.Tree
	for _, l := range lines(text) {
		if m := versionUnit.FindStringSubmatch(l); m != nil {
			image = r.unit(m[1])
			image["image"] = m[2]
		} else if m := versionSW.FindStringSubmatch(l); m != nil && image != nil {
			image["version"] = m[1]
		} else if m := versionHW.FindStringSubmatch(l); m != nil {
			r.tree["model"] = m[1]
		} else if m := versionModule.FindStringSubmatch(l); m != nil {
			module = r.unit(m[1])
			mods, _ := module[nodeModule].([]conf.Tree)
			module[nodeModule] = append(mods, conf.Tree{"slot": m[2], "description": strings.TrimSpace(m[3])})
		} else if m := versionSerial.FindStringSubmatch(l); m != nil && module != nil {
			if _, ok := module["serial"]; !ok {
				module["serial"] = m[1]
			}
		} else if m := versionUptime.FindStringSubmatch(l); m != nil {
			if d, ok := session.ParseUptime("uptime is " + m[2]); ok {
				r.put(r.unit(m[1]), s, "uptime", strconv.Itoa(int(d/time.Second)))
			}
		} else if m := versionStarted.FindStringSubmatch(l); m != nil {
			r.tree["started"] = m[1]
		}
	}
}

// stackRow is a unit in "show stack" of an ICX6610 stack on 08.0.30u:
//
//	ID   Type          Role    Mac Address    Pri State   Comment
//	1  S ICX6610-48    standby 0200.0000.0001   0 remote  Ready
var stackRow = regexp.MustCompile(`^([0-9]+)\s+([SD])\s+(\S+)\s+(\S+)\s+([0-9a-f]{4}\.[0-9a-f]{4}\.[0-9a-f]{4})\s+([0-9]+)\s+(\S+)\s*(.*)$`)

var stackConfigurations = map[string]string{"S": "static", "D": "dynamic"}

func (r *hardwareReader) stack(text string) {
	s := hardwareRoot.Child(nodeUnit)
	for _, l := range lines(text) {
		m := stackRow.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		u := r.unit(m[1])
		u["configuration"], u["model"], u["role"], u["mac"], u["state"] = stackConfigurations[m[2]], m[3], m[4], m[5], m[7]
		r.put(u, s, "priority", m[6])
		if m[8] != "" {
			u["comment"] = m[8]
		}
	}
}

var (
	chassisUnit = regexp.MustCompile(`^The stack unit ([0-9]+) chassis info:`)
	// chassisPower is a power supply: "Power supply present, status ok",
	// "Power supply 2 (AC - Regular) present, status ok", "Power supply 1
	// not present" (the last not seen).
	chassisPower = regexp.MustCompile(`^Power supply\s*([0-9]+)?\s*(?:\(([^)]*)\))?\s*(not present|present, status (\S+))`)
	// chassisFan is a fan: "Fan 1 ok, speed (auto): [[1]]<->2", "Fan 2 not
	// present".
	chassisFan      = regexp.MustCompile(`^Fan ([0-9]+) (ok|failed|not present|[a-z ]+?)(?:, speed \([a-z]+\): (.*))?$`)
	chassisFanSpeed = regexp.MustCompile(`\[\[([0-9]+)\]\]`)
	chassisSensor   = regexp.MustCompile(`^(\S.*) Temperature Readings:$`)
	chassisReading  = regexp.MustCompile(`^\s+(Current temperature|Warning level|Shutdown level)[ .]*: ([0-9.]+) deg-C`)
)

// chassisIgnored start the lines of "show chassis" the model has no leaf
// for.
var chassisIgnored = []string{
	"Model Number:", "Serial Number:", "Firmware Ver:", "Power supply", "Power Supply", "Fanless model",
	"Fan controlled temperature", "Fan speed switching", "Speed ", "Fan ", "Boot Prom MAC", "Management MAC",
}

// notPresent is how the switch tells of a slot without its part.
const notPresent = "not present"

// chassis reads "show chassis" of an ICX6430-C12 and an ICX6610 stack on
// 08.0.30u: per unit its power supplies, fans and temperature sensors.
func (r *hardwareReader) chassis(text string) {
	s := hardwareRoot.Child(nodeUnit)
	// A switch that names no unit is unit 1.
	unit := func(u conf.Tree) conf.Tree {
		if u == nil {
			return r.unit("1")
		}
		return u
	}
	var cur, sensor conf.Tree
	add := func(list string, e conf.Tree) {
		u := unit(cur)
		entries, _ := u[list].([]conf.Tree)
		u[list] = append(entries, e)
	}
	for _, l := range lines(text) {
		trimmed := strings.TrimSpace(l)
		switch {
		case trimmed == "":
		case chassisUnit.MatchString(l):
			cur, sensor = r.unit(chassisUnit.FindStringSubmatch(l)[1]), nil
		case chassisPower.MatchString(l):
			m := chassisPower.FindStringSubmatch(l)
			if m[3] == notPresent {
				continue
			}
			e := conf.Tree{leafID: cmpOr(m[1], "1"), "status": m[4]}
			if m[2] != "" {
				e["type"] = m[2]
			}
			add(nodePowerSupply, e)
		case chassisFan.MatchString(l):
			m := chassisFan.FindStringSubmatch(l)
			e := conf.Tree{leafID: m[1], "status": m[2]}
			if sp := chassisFanSpeed.FindStringSubmatch(m[3]); sp != nil {
				r.put(e, s.Child(nodeFan), "speed", sp[1])
			}
			add(nodeFan, e)
		case chassisSensor.MatchString(l):
			sensor = conf.Tree{"sensor": chassisSensor.FindStringSubmatch(l)[1]}
			add(nodeTemperature, sensor)
		case chassisReading.MatchString(l):
			m := chassisReading.FindStringSubmatch(l)
			if sensor == nil {
				r.skip(showChassis + ": " + trimmed)
				continue
			}
			name := map[string]string{"Current temperature": "current", "Warning level": "warning", "Shutdown level": "shutdown"}[m[1]]
			r.put(sensor, s.Child(nodeTemperature), name, m[2])
		case hasPrefix(trimmed, chassisIgnored):
		default:
			r.skip(showChassis + ": " + trimmed)
		}
	}
}

func hasPrefix(s string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// cmpOr is s, or def when s is empty.
func cmpOr(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

var (
	memoryTotal   = regexp.MustCompile(`^Total DRAM: ([0-9]+) bytes`)
	memoryDynamic = regexp.MustCompile(`^\s*Dynamic memory: ([0-9]+) bytes total, ([0-9]+) bytes free, ([0-9]+)% used`)
)

// memory reads "show memory" of an ICX6430 and an ICX6610 stack on
// 08.0.30u.
func (r *hardwareReader) memory(text string) {
	s := hardwareRoot.Child(nodeUnit).Child(nodeMemory)
	var mem conf.Tree
	of := func() conf.Tree {
		if mem == nil {
			mem = conf.Tree{}
			r.unit("1")[nodeMemory] = mem
		}
		return mem
	}
	for _, l := range lines(text) {
		if m := unitHead.FindStringSubmatch(l); m != nil {
			mem = conf.Tree{}
			r.unit(m[1])[nodeMemory] = mem
		} else if m := memoryTotal.FindStringSubmatch(l); m != nil {
			r.put(of(), s, "total", m[1])
		} else if m := memoryDynamic.FindStringSubmatch(l); m != nil {
			r.put(of(), s, "dynamic-total", m[1])
			r.put(of(), s, "dynamic-free", m[2])
			r.put(of(), s, "used", m[3])
		} else if strings.TrimSpace(l) != "" {
			r.skip(showMemory + ": " + l)
		}
	}
}

// cpuAverage is a line of "show cpu": "5   sec avg:  1 percent busy".
var cpuAverage = regexp.MustCompile(`^([0-9]+)\s+sec avg:\s*([0-9]+) percent busy`)

func (r *hardwareReader) cpu(text string) {
	s := hardwareRoot.Child(nodeCPU)
	cpu := conf.Tree{}
	for _, l := range lines(text) {
		if m := cpuAverage.FindStringSubmatch(l); m != nil {
			if name := "busy-" + m[1] + "-sec"; s.Child(name) != nil {
				r.put(cpu, s, name, m[2])
			}
		}
	}
	if len(cpu) > 0 {
		r.tree[nodeCPU] = cpu
	}
}

// mediaRow is a line of "show media": "Port 1/3/1:  Type : 10GE SR 300m
// (SFP +)".
var mediaRow = regexp.MustCompile(`^Port\s+(\S+?):\s+Type\s*:\s*(.*)$`)

func (r *hardwareReader) media(text string) {
	var entries []conf.Tree
	for _, l := range lines(text) {
		m := mediaRow.FindStringSubmatch(l)
		switch {
		case m != nil && entry(entries, "port", m[1]) == nil:
			entries = append(entries, conf.Tree{"port": m[1], "type": strings.Join(strings.Fields(m[2]), " ")})
		case m == nil && strings.TrimSpace(l) != "":
			r.skip(showMedia + ": " + l)
		}
	}
	if len(entries) > 0 {
		r.tree[nodeMedia] = entries
	}
}
