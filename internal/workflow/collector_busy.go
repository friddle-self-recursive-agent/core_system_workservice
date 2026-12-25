package workflow

// EventBusy reports whether an observation still has a live owner, including
// suspended owners waiting on an approval or an external receipt.
func (r *RunLog) EventBusy(id string) bool {
	if r == nil || id == "" {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.ring) - 1; i >= 0; i-- {
		v := &r.ring[i]
		if v.EventID == id && (v.Status == RunTriggered || v.Status == RunRunning || v.Status == RunSuspended) {
			return true
		}
	}
	return false
}
