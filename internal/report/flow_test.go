package report

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var bandPattern = regexp.MustCompile(`^M0,([\d.]+) C50,([\d.]+) 50,([\d.]+) 100,([\d.]+) L100,([\d.]+) C50,([\d.]+) 50,([\d.]+) 0,([\d.]+)Z$`)

// ends reads a band's outline back: where it starts and how thick it is on
// the left, and the same on the right.
func ends(t *testing.T, band FlowBand) (y0 float64, t0 float64, y1 float64, t1 float64) {
	t.Helper()
	found := bandPattern.FindStringSubmatch(band.D)
	if found == nil {
		t.Fatalf("band outline %q is not the shape the page draws", band.D)
	}
	number := func(index int) float64 {
		value, err := strconv.ParseFloat(found[index], 64)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	return number(1), number(8) - number(1), number(4), number(5) - number(4)
}

func number(t *testing.T, text string) float64 {
	t.Helper()
	value, err := strconv.ParseFloat(text, 64)
	if err != nil {
		t.Fatalf("%q is not a number", text)
	}
	return value
}

func near(a float64, b float64) bool {
	return math.Abs(a-b) < 0.25
}

func TestLayoutFlow(t *testing.T) {
	// Two sources give 300 and 100 to two kinds; one kind is read by both
	// tools and the other by one.
	sources := []FlowNode{{Key: "s0", weight: 300}, {Key: "s1", weight: 100}}
	kinds := []FlowNode{{Key: "k-rule", Class: "k-rule", weight: 100}, {Key: "k-skill", Class: "k-skill", weight: 300}}
	tools := []FlowNode{{Key: "t0", weight: 400}, {Key: "t1", weight: 300}}
	left := []flowLink{
		{from: 0, to: 0, weight: 100, class: "k-rule", title: "a"},
		{from: 0, to: 1, weight: 200, class: "k-skill", title: "b"},
		{from: 1, to: 1, weight: 100, class: "k-skill", title: "c"},
	}
	right := []flowLink{
		{from: 0, to: 0, weight: 100, class: "k-rule"},
		{from: 1, to: 0, weight: 300, class: "k-skill"},
		{from: 1, to: 1, weight: 300, class: "k-skill"},
	}
	flow := layoutFlow(sources, kinds, tools, left, right)
	if !flow.Present || len(flow.Left) != 3 || len(flow.Right) != 3 {
		t.Fatalf("flow = %+v", flow)
	}

	// A box is as tall as its share of the whole: 400 is the plot's height.
	heights := map[string]float64{}
	tops := map[string]float64{}
	for _, node := range append(append(append([]FlowNode{}, flow.Sources...), flow.Kinds...), flow.Tools...) {
		heights[node.Key], tops[node.Key] = number(t, node.H), number(t, node.Y)
		if label, sub := number(t, node.LabelY), number(t, node.SubY); !(label < sub && sub < tops[node.Key]) {
			t.Errorf("%s: label at %v and %v, box at %v: the label goes above the box", node.Key, label, sub, tops[node.Key])
		}
	}
	for key, want := range map[string]float64{"s0": 150, "s1": 50, "k-rule": 50, "k-skill": 150, "t0": 200, "t1": 150} {
		if !near(heights[key], want) {
			t.Errorf("%s is %v tall, want %v", key, heights[key], want)
		}
	}
	// The drawing is as tall as its tallest column, and no box leaves it.
	height := number(t, flow.Height)
	for key := range heights {
		if tops[key] < flowLabel-0.25 || tops[key]+heights[key] > height {
			t.Errorf("%s reaches from %v to %v in a drawing %v tall", key, tops[key], tops[key]+heights[key], height)
		}
	}

	// On the left the bands share out each box between them.
	used := map[string]float64{}
	for _, band := range flow.Left {
		y0, t0, y1, t1 := ends(t, band)
		if !near(y0, tops[band.From]+used["from"+band.From]) || !near(y1, tops[band.To]+used["to"+band.To]) {
			t.Errorf("band %s to %s starts at %v and ends at %v, off its boxes", band.From, band.To, y0, y1)
		}
		used["from"+band.From] += t0
		used["to"+band.To] += t1
	}
	for _, key := range []string{"s0", "s1"} {
		if !near(used["from"+key], heights[key]) {
			t.Errorf("the bands leaving %s add up to %v, want its height %v", key, used["from"+key], heights[key])
		}
	}
	for _, key := range []string{"k-rule", "k-skill"} {
		if !near(used["to"+key], heights[key]) {
			t.Errorf("the bands reaching %s add up to %v, want its height %v", key, used["to"+key], heights[key])
		}
	}

	// On the right a kind read by two tools sends each the whole of it:
	// both bands start at the top of its box, and stack at the tools.
	toolUsed := map[string]float64{}
	for _, band := range flow.Right {
		y0, t0, y1, t1 := ends(t, band)
		if !near(y0, tops[band.From]) || !near(t0, heights[band.From]) {
			t.Errorf("band %s to %s leaves at %v, %v thick; want the whole box from %v", band.From, band.To, y0, t0, tops[band.From])
		}
		if !near(y1, tops[band.To]+toolUsed[band.To]) {
			t.Errorf("band %s to %s arrives at %v, want %v", band.From, band.To, y1, tops[band.To]+toolUsed[band.To])
		}
		toolUsed[band.To] += t1
	}
	for _, key := range []string{"t0", "t1"} {
		if !near(toolUsed[key], heights[key]) {
			t.Errorf("the bands reaching %s add up to %v, want its height %v", key, toolUsed[key], heights[key])
		}
	}
	if flow.Left[0].Class != "k-rule" || flow.Left[0].Title != "a" || flow.Left[0].From != "s0" || flow.Left[0].To != "k-rule" {
		t.Errorf("first band = %+v", flow.Left[0])
	}
}

func TestLayoutFlowKeepsASmallFileInSight(t *testing.T) {
	sources := []FlowNode{{Key: "s0", weight: 100000}}
	kinds := []FlowNode{{Key: "k-skill", weight: 99999}, {Key: "k-mcp", weight: 1}}
	tools := []FlowNode{{Key: "t0", weight: 100000}}
	flow := layoutFlow(sources, kinds, tools,
		[]flowLink{{from: 0, to: 0, weight: 99999}, {from: 0, to: 1, weight: 1}},
		[]flowLink{{from: 0, to: 0, weight: 99999}, {from: 1, to: 0, weight: 1}})
	if got := number(t, flow.Kinds[1].H); got < flowMin {
		t.Fatalf("a kind with one token is %v tall, want at least %v", got, flowMin)
	}
}

func TestLayoutFlowOfNothing(t *testing.T) {
	if flow := layoutFlow(nil, nil, nil, nil, nil); flow.Present || flow.Height != "" {
		t.Fatalf("a flow of nothing = %+v", flow)
	}
	// Kinds with no weight are nothing to draw either.
	if flow := layoutFlow([]FlowNode{{weight: 0}}, []FlowNode{{weight: 0}}, nil, nil, nil); flow.Present {
		t.Fatal("a flow with no weight is drawn")
	}
}

func TestBandOutline(t *testing.T) {
	got := band(10, 5, 40.25, 7)
	if got != "M0,10.0 C50,10.0 50,40.2 100,40.2 L100,47.2 C50,47.2 50,15.0 0,15.0Z" {
		t.Fatalf("band = %q", got)
	}
	if strings.ContainsAny(got, "eE") {
		t.Fatal("a band's numbers are written with an exponent")
	}
}
