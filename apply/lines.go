package apply

import (
	"github.com/uubk/icx-gnmi/v2/plan"
	"github.com/uubk/icx-gnmi/v2/session"
)

// Lines are the steps of p as the session types them, with the checks the
// plan knows of.
func Lines(p plan.Plan) []session.Line {
	out := make([]session.Line, len(p.Steps))
	for i, st := range p.Steps {
		out[i] = session.Line{
			Text: st.Line, Mode: session.Mode(st.Mode), Notes: st.Notes, Continuation: st.Continuation,
			Secrets: st.Secrets, Renames: st.Renames, Host: st.Host,
		}
		switch {
		case st.Kind == plan.Command:
			out[i].Move = session.MoveStay
		case st.Moves:
			out[i].Move = session.MoveChange
		}
	}
	return out
}
