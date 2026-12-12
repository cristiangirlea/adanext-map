package jobs

func (q Quota) Release(id string) {
	delete(q, id)
}
