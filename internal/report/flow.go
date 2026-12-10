package report

import (
	"fmt"
	"strconv"
)

// The flow drawing has three columns: the sources a mount takes files from,
// the kinds of file, and the tools that read them. A band joins a source to
// each kind it gives and a kind to each tool that reads it, and is as thick
// as the tokens it stands for.
//
// It is laid out here and drawn by the page as plain SVG. Heights are in
// pixels. Across, a band is drawn in a box 100 wide that the page stretches
// between two columns, so the drawing fills whatever width it is given and
// its text stays the size of the page's text.

// FlowNode is one box of the drawing: a source, a kind or a tool.
type FlowNode struct {
	// Key names the node for the page's script: s0, k-skill, t-claude.
	Key   string
	Label string
	// Full is the label before it was cut to fit, for a tooltip.
	Full string
	// Sub is the second line of the label.
	Sub string
	// Commit is the start of the commit a source's files came from. It is
	// written before Sub where there is room.
	Commit string
	// Class colors a kind's box; empty for a source or a tool.
	Class string
	// Filter is what a kind's box picks in the list of files.
	Filter string
	// Y and H place the box; LabelY and SubY the two lines of text above.
	Y, H         string
	LabelY, SubY string

	weight int64
	y, h   float64
}

// FlowBand is one band between two boxes.
type FlowBand struct {
	// D is the band's outline, in a box 100 wide and as tall as the drawing.
	D     string
	Class string
	// From and To are the keys of the boxes it joins.
	From, To string
	// Title says what the band stands for, for a tooltip and a screen reader.
	Title string
}

// Flow is the whole drawing.
type Flow struct {
	// Present is false when there is nothing to draw.
	Present bool
	Height  string
	// ByFiles is true when no file's size is known, so the bands are as
	// thick as the number of files and not their tokens.
	ByFiles bool
	Sources []FlowNode
	Kinds   []FlowNode
	Tools   []FlowNode
	// Left joins sources to kinds, Right kinds to tools.
	Left  []FlowBand
	Right []FlowBand
}

// flowLink is the weight that goes from one box to another.
type flowLink struct {
	from, to int
	weight   int64
	class    string
	title    string
}

const (
	// flowLabel is the room above each box for its two lines of text.
	flowLabel = 38.0
	flowGap   = 14.0
	// flowMin is the least a box is tall, so one small file is still seen.
	flowMin = 4.0
	// flowPlot is the height the tallest of the first two columns' boxes
	// add up to.
	flowPlot = 200.0
)

func px(value float64) string {
	return strconv.FormatFloat(value, 'f', 1, 64)
}

// layoutColumn stacks a column's boxes from the top and returns how far
// down it reaches.
func layoutColumn(nodes []FlowNode, scale float64) float64 {
	y := 0.0
	for index := range nodes {
		node := &nodes[index]
		node.h = float64(node.weight) * scale
		if node.h < flowMin {
			node.h = flowMin
		}
		y += flowLabel
		node.y = y
		y += node.h + flowGap
	}
	if len(nodes) > 0 {
		y -= flowGap
	}
	return y
}

// centerColumn moves a column down so it sits in the middle of the drawing.
func centerColumn(nodes []FlowNode, height float64, total float64) {
	shift := (total - height) / 2
	for index := range nodes {
		node := &nodes[index]
		node.y += shift
		node.Y, node.H = px(node.y), px(node.h)
		node.LabelY, node.SubY = px(node.y-22), px(node.y-7)
	}
}

// band draws the outline of a band from the span [y0, y0+t0] on the left to
// the span [y1, y1+t1] on the right.
func band(y0 float64, t0 float64, y1 float64, t1 float64) string {
	return fmt.Sprintf("M0,%s C50,%s 50,%s 100,%s L100,%s C50,%s 50,%s 0,%sZ",
		px(y0), px(y0), px(y1), px(y1), px(y1+t1), px(y1+t1), px(y0+t0), px(y0+t0))
}

// share is the part of a box's height that weight takes.
func share(node FlowNode, weight int64) float64 {
	if node.weight <= 0 {
		return 0
	}
	return node.h * float64(weight) / float64(node.weight)
}

// layoutFlow places the boxes and draws the bands. left holds the links
// from a source to a kind, in the order of the sources and then the kinds;
// right the links from a kind to a tool, in the order of the kinds and then
// the tools. Nodes carry their weight; links index into the node lists.
//
// A file mounted for two tools is read by both, so the bands that leave a
// kind can add up to more than the kind holds. They start together at the
// top of the kind's box and lie over each other there, and stack at the
// tool's end, where each tool's box is as tall as what that tool reads.
func layoutFlow(sources []FlowNode, kinds []FlowNode, tools []FlowNode, left []flowLink, right []flowLink) Flow {
	flow := Flow{}
	var total int64
	for _, node := range kinds {
		total += node.weight
	}
	if total <= 0 || len(sources) == 0 {
		return flow
	}
	flow.Present = true
	scale := flowPlot / float64(total)

	sourceHeight := layoutColumn(sources, scale)
	kindHeight := layoutColumn(kinds, scale)
	toolHeight := layoutColumn(tools, scale)
	height := sourceHeight
	for _, other := range []float64{kindHeight, toolHeight} {
		if other > height {
			height = other
		}
	}
	centerColumn(sources, sourceHeight, height)
	centerColumn(kinds, kindHeight, height)
	centerColumn(tools, toolHeight, height)
	flow.Height = px(height + 2)

	// Each box hands out its height from the top, a band at a time.
	sourceUsed := make([]float64, len(sources))
	kindUsed := make([]float64, len(kinds))
	for _, link := range left {
		from, to := sources[link.from], kinds[link.to]
		t0, t1 := share(from, link.weight), share(to, link.weight)
		flow.Left = append(flow.Left, FlowBand{
			D:     band(from.y+sourceUsed[link.from], t0, to.y+kindUsed[link.to], t1),
			Class: link.class, From: from.Key, To: to.Key, Title: link.title,
		})
		sourceUsed[link.from] += t0
		kindUsed[link.to] += t1
	}
	toolUsed := make([]float64, len(tools))
	for _, link := range right {
		from, to := kinds[link.from], tools[link.to]
		t0, t1 := share(from, link.weight), share(to, link.weight)
		flow.Right = append(flow.Right, FlowBand{
			D:     band(from.y, t0, to.y+toolUsed[link.to], t1),
			Class: link.class, From: from.Key, To: to.Key, Title: link.title,
		})
		toolUsed[link.to] += t1
	}

	flow.Sources, flow.Kinds, flow.Tools = sources, kinds, tools
	return flow
}
