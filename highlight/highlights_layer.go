package highlight

// HighlightsLayer holds one Highlights per priority.
// Highlights keeps a copy of each SpanTemplate. If a pointer is passed as the
// SpanTemplate, the data is shared with the original struct.
type HighlightsLayer []*Highlights

// NewHighlightsLayer returns a layer with a slot for every priority already
// in place. The slots of a layer are then never added while the editor is
// running, so the draw goroutine can read the layer while the event loop
// replaces the spans of a slot.
func NewHighlightsLayer() *HighlightsLayer {
	h := make(HighlightsLayer, LayerSpell+1)
	for i := range h {
		h[i] = NewHighlights()
	}
	return &h
}

func (h *HighlightsLayer) GetSpanTemplate(priority, index int) *SpanTemplate {
	if priority < 0 || priority >= len(*h) {
		return nil
	}

	return (*h)[priority].spanTemplate(index)
}

func (h *HighlightsLayer) Highlights(priorityIndex int) *Highlights {
	for len(*h) <= priorityIndex {
		*h = append(*h, &Highlights{})
	}

	return (*h)[priorityIndex]
}

// Peek, unlike Highlights, does not create the slot for priorityIndex.
// It returns nil if the slot does not exist yet. Use it on the read side,
// such as FindHighlightSpan, to check without side effects whether this
// layer has data for priorityIndex. Highlights() is for the write side
// (allocating before AppendSpan, Clear); calling it creates the slot, so it
// cannot be used in place of a nil check.
func (h *HighlightsLayer) Peek(priorityIndex int) *Highlights {
	if priorityIndex < 0 || priorityIndex >= len(*h) {
		return nil
	}

	return (*h)[priorityIndex]
}

// Version is the sum of slot versions. Each slot version increases whenever
// its spans change, so the sum invalidates cached row styles on updates.
func (h *HighlightsLayer) Version() uint64 {
	var v uint64
	for _, hl := range *h {
		if hl != nil {
			v += hl.Version()
		}
	}
	return v
}

// StyleVersion is Version for the layers that give a text its style
// (LayerSyntax to LayerSelection), the ones FindHighlightSpan reads. The
// layers painted over the cells (LayerCursor, LayerMark, LayerSpell) are left
// out: a change of them does not change a cached style, so it must not make
// the rows look their styles up again.
func (h *HighlightsLayer) StyleVersion() uint64 {
	var v uint64
	for i, hl := range *h {
		if i > LayerSelection {
			break
		}
		if hl != nil {
			v += hl.Version()
		}
	}
	return v
}

func (h *HighlightsLayer) MaxPriority() int {
	return len(*h) - 1
}

func (h *HighlightsLayer) SpanLength(priority int) int {
	if priority < 0 || priority >= len(*h) {
		return 0
	}

	return (*h)[priority].SpansLength()
}

func (h *HighlightsLayer) SetSpan(
	priority int,
	index int,
	span *SpanTemplate,
) {
	h.Highlights(priority).SetSpan(index, span)
}
