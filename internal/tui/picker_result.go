package tui

func (p *switcher) add(e paletteEntry) {
	p.source = append(p.source, e)
	p.labels = append(p.labels, e.title+" "+e.detail)
}

type pickerResult struct {
	target        *switcher
	relationships *relationshipMap
	entries       []paletteEntry
	note          string
	failed        bool
}

func (m *Model) finishPicker(msg pickerResult) {
	p := msg.target
	if p == nil || p != m.picker {
		return
	}
	m.finishWork(searchWork, msg.failed)
	p.loading = false
	p.note = msg.note
	if msg.relationships != nil {
		p.relationships = msg.relationships
		return
	}
	p.entries, p.source, p.labels = nil, []paletteEntry{}, nil
	for _, e := range msg.entries {
		p.add(e)
	}
}
