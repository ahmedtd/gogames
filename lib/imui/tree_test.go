package imui

import "testing"

// TestTree: a node opens and closes on a click, its children indented
// under it; a selectable node's label selects it and its arrow opens it;
// a leaf only reports clicks.
func TestTree(t *testing.T) {
	c := newTestContext(t)
	var groups, picked, leaf TreeResult
	var set *bool
	ui := func() {
		groups = c.TreeNode("Groups", TreeOpts{SetOpen: set})
		if groups.Open {
			c.Button("Inside")
			picked = c.TreeNode("Pick", TreeOpts{Select: true})
			if picked.Open {
				leaf = c.TreeNode("Leaf", TreeOpts{Leaf: true})
				c.TreePop()
			}
			c.TreePop()
		}
		c.Button("After")
	}
	frame(c, Input{}, ui)
	if _, ok := c.FindItem("Inside"); ok || groups.Open {
		t.Fatal("closed, its children are drawn")
	}
	clickOn(t, c, "Groups", ui)
	frame(c, Input{}, ui)
	in, ok := c.FindItem("Inside")
	g, _ := c.FindItem("Groups")
	if !ok || !groups.Open {
		t.Fatal("a click didn't open it")
	}
	if in.Rect.X0 <= g.Rect.X0 {
		t.Errorf("child at x %v, not indented from %v", in.Rect.X0, g.Rect.X0)
	}
	after, _ := c.FindItem("After")
	if after.Rect.X0 != g.Rect.X0 {
		t.Errorf("after the tree at x %v, want %v", after.Rect.X0, g.Rect.X0)
	}

	// A selectable node: its label reports a click and stays closed.
	clickOn(t, c, "Pick", ui)
	if !picked.Clicked {
		t.Error("a click on a selectable label wasn't reported")
	}
	frame(c, Input{}, ui)
	if picked.Open {
		t.Error("a click on a selectable label opened it")
	}
	// Its arrow opens it.
	it, _ := c.FindItem("Pick")
	x, y := it.Rect.X0+2, (it.Rect.Y0+it.Rect.Y1)/2
	frame(c, at(x, y, true), ui)
	frame(c, at(x, y, false), ui)
	if picked.Clicked {
		t.Error("the arrow reported a click on the label")
	}
	frame(c, Input{}, ui)
	if !picked.Open {
		t.Fatal("the arrow didn't open it")
	}
	clickOn(t, c, "Leaf", ui)
	if !leaf.Clicked || leaf.Open {
		t.Errorf("leaf: %+v", leaf)
	}

	// Closed from outside.
	closed := false
	set = &closed
	frame(c, Input{}, ui)
	set = nil
	frame(c, Input{}, ui)
	if groups.Open {
		t.Error("SetOpen didn't close it")
	}
}
