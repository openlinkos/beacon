package metrics

// Samples returns what the metric registered as name holds now, as a scrape would see it; nil for a
// name nobody registered. The console reads a few of them (when each probe location last wrote, say)
// rather than keeping a second record of the same thing.
func (m *Metrics) Samples(name string) []Sample {
	m.mu.Lock()
	var fn func() []Sample
	for _, g := range m.gauges {
		if g.name == name {
			fn = g.fn
		}
	}
	m.mu.Unlock()
	if fn == nil {
		return nil
	}
	return fn()
}
