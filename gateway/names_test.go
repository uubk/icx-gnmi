package gateway

// Names of the gateway as its clients see them: flags of one target, the
// targets file, the nodes of its own models, the labels of its metrics and
// the prefix of a host key it keeps.
const (
	flagName   = "name"
	flagConfig = "config"

	gatewayKey    = "gateway.json"
	keyDefaults   = "defaults"
	hostKeyPrefix = "host-key."

	ownTop    = "gateway"
	ownTarget = "target"

	stReachable = "reachable"
	stError     = "error"
	stHostKey   = "host-key"

	labelTarget  = "target"
	labelSession = "session"
	labelArea    = "area"
	labelStatus  = "status"
	labelResult  = "result"
)
