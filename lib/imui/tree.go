package imui

// Trees: rows that open to show the rows under them, indented.

// TreeOpts are a tree node's options.
type TreeOpts struct {
	// Leaf is a node with nothing under it: no arrow, never open.
	Leaf bool
	// DefaultOpen opens the node the first time it is shown.
	DefaultOpen bool
	// Selected draws the row selected.
	Selected bool
	// Select makes a click on the label select the node (reported as
	// Clicked) rather than open or close it; the arrow still does.
	Select bool
	// Marked shows a dot at the row's right, for a node with something
	// to notice under it (a changed slider).
	Marked bool
	// Dim draws the label dimmed.
	Dim bool
	// SetOpen, if not nil, opens or closes the node now (to show a
	// selection made elsewhere).
	SetOpen *bool
}

// TreeResult is what a tree node did this frame.
type TreeResult struct {
	// Open is whether the node is open: draw what is under it, then
	// call TreePop.
	Open bool
	// Clicked reports a click on the row's label.
	Clicked bool
}

// TreeNode is a row of a tree: an arrow that opens and closes it, then
// its label. Open, the rows until TreePop are under it, indented, with
// their IDs under its. Its width is its label's, so items after
// SameLine sit beside it.
func (c *Context) TreeNode(label string, o TreeOpts) TreeResult {
	id := c.GetID(label)
	txt := shown(label)
	open, known := c.treeOpen[id]
	if !known {
		open = o.DefaultOpen
	}
	if o.SetOpen != nil {
		open = *o.SetOpen
	}
	if o.Leaf {
		open = false
	}
	arrow := c.m.frameH
	r := c.place(arrow+c.font.Measure(txt)+2*c.m.padX, c.m.frameH)
	c.item(id, txt, r)
	hover, held, clicked := c.press(id, r)
	var res TreeResult
	if clicked {
		onArrow := c.in.MouseX < r.X0+arrow
		switch {
		case !o.Leaf && (onArrow || !o.Select):
			open = !open
			if !onArrow {
				res.Clicked = true
			}
		default:
			res.Clicked = true
		}
	}
	if !o.Leaf {
		c.treeOpen[id] = open
	}
	if o.Selected || hover || held {
		c.frame(r, o.Selected, hover || held)
	}
	if !o.Leaf {
		col := c.Style.Colors.TextDim
		cx, cy := r.X0+arrow/2, r.Y0+arrow/2
		s := float32(int(arrow / 4))
		if open {
			c.dl.Triangle(cx-s, cy-s/2, cx+s, cy-s/2, cx, cy+s/2+s/2, col)
		} else {
			c.dl.Triangle(cx-s/2, cy-s, cx-s/2, cy+s, cx+s, cy, col)
		}
	}
	col := c.Style.Colors.Text
	if o.Dim {
		col = c.Style.Colors.TextDim
	}
	c.dl.Text(r.X0+arrow+c.m.padX, c.baseline(r.Y0, r.H()), txt, col)
	if o.Marked {
		m := c.m.marker
		c.dl.RectFilled(Rect{r.X1 - 2*m, r.Y0 + m, r.X1 - m, r.Y0 + 2*m}, c.Style.Colors.Marker)
	}
	res.Open = open
	if open {
		w := c.win()
		c.treeIndent = append(c.treeIndent, arrow)
		w.x0 += arrow
		c.PushID(label)
	}
	return res
}

// TreePop ends the rows under an open TreeNode.
func (c *Context) TreePop() {
	n := len(c.treeIndent)
	if n == 0 {
		panic("imui: TreePop without an open TreeNode")
	}
	c.win().x0 -= c.treeIndent[n-1]
	c.treeIndent = c.treeIndent[:n-1]
	c.PopID()
}
