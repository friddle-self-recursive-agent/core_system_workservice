package lifecycle

// SystemStateRank orders lifecycle states by how strongly they should surface
// on an ancestor system. Larger ranks are worse. Deleted systems never drag
// an ancestor's state; their own state remains delete.
func SystemStateRank(state string) int {
	switch state {
	case "insync":
		return 0
	case "syncing":
		return 10
	case "waiting":
		return 20
	case "disable":
		return 30
	case "predelete":
		return 40
	case "design":
		return 50
	case "depending":
		return 60
	case "outofsync":
		return 70
	case "delete":
		return 100
	default:
		return 45
	}
}

// RollupSystemState returns the worst state among the system itself and its
// non-deleted descendants. A deleted system keeps its own terminal state.
func RollupSystemState(own string, descendants []string, stateOf func(string) string) string {
	if own == "delete" {
		return own
	}
	worst := own
	for _, name := range descendants {
		state := stateOf(name)
		if state == "" || state == "delete" {
			continue
		}
		if worst == "" || SystemStateRank(state) > SystemStateRank(worst) {
			worst = state
		}
	}
	return worst
}
