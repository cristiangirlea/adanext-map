package jobs

type Quota map[string]bool

func (q Quota) Cancel(id string) {
	if !q[id] {
		return
	}
	q.Release("")
}
