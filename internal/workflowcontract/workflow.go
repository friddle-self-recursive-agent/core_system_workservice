package workflowcontract

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"sync"

	"gopkg.in/yaml.v3"
)

type Phase struct {
	Name, Phase string
	Ref         string `yaml:"nodeRef"`
}

type Edge struct {
	From, On, To string
	Bind         map[string]string
}

type spec struct {
	Contract    string
	DesignRef   string `yaml:"designRef"`
	Phases      []Phase
	Transitions []Edge
}

type edgeKey struct{ phase, event string }
type point struct {
	name string
	definition
}

type Graph struct {
	scope, designRef string
	nodes            map[string]point
	edges            map[edgeKey]Edge
}

// Compile accepts acyclic graphs. No implicit ordering or fallback edges.
func (c *Catalog) Compile(raw []byte) (*Graph, error) {
	var o object
	d := yaml.NewDecoder(bytes.NewReader(raw))
	d.KnownFields(true)
	if err := d.Decode(&o); err != nil {
		return nil, err
	}
	if _, err := c.validate(o); err != nil {
		return nil, err
	}
	if err := d.Decode(&yaml.Node{}); err != io.EOF {
		return nil, fmt.Errorf("expected one workflow document")
	}
	var s spec
	encoded, err := yaml.Marshal(o.Spec)
	if err != nil {
		return nil, err
	}
	d = yaml.NewDecoder(bytes.NewReader(encoded))
	d.KnownFields(true)
	if err := d.Decode(&s); err != nil {
		return nil, err
	}
	if o.Kind != "Workflow" || s.Contract != "strict-v1" || !c.hasDoc(s.DesignRef) {
		return nil, fmt.Errorf("expected a documented strict-v1 Workflow")
	}
	g := &Graph{o.Metadata.Scope, s.DesignRef, map[string]point{}, map[edgeKey]Edge{}}
	names := map[string]bool{}
	for _, p := range s.Phases {
		n, ok := c.nodes[p.Ref]
		if !ok || p.Phase == "" || p.Name == "" || names[p.Name] || g.nodes[p.Phase].name != "" {
			return nil, fmt.Errorf("unknown node or ambiguous phase %s", p.Phase)
		}
		if (n.action.Control == Start) != (p.Phase == "Idle") {
			return nil, fmt.Errorf("invalid start phase")
		}
		names[p.Name] = true
		g.nodes[p.Phase] = point{p.Name, n}
	}
	if g.nodes["Idle"].name == "" {
		return nil, fmt.Errorf("missing start")
	}
	for _, e := range s.Transitions {
		key := edgeKey{e.From, e.On}
		if _, ok := g.edges[key]; ok {
			return nil, fmt.Errorf("ambiguous edge %v", key)
		}
		target, ok := g.nodes[e.To]
		if !ok {
			return nil, fmt.Errorf("unknown target %s", e.To)
		}
		ports, ok := g.nodes[e.From].Outputs[e.On]
		if !ok {
			return nil, fmt.Errorf("undeclared outcome %v", key)
		}
		if len(target.Inputs) != len(e.Bind) {
			return nil, fmt.Errorf("incomplete binding to %s", e.To)
		}
		for input, typ := range target.Inputs {
			if ports[e.Bind[input]] != typ {
				return nil, fmt.Errorf("incompatible input %s.%s", e.To, input)
			}
		}
		e.Bind = maps.Clone(e.Bind)
		g.edges[key] = e
	}
	seen := map[string]int{}
	var visit func(string) error
	visit = func(at string) error {
		if seen[at] == 1 {
			return fmt.Errorf("unbounded cycle at %s", at)
		}
		if seen[at] == 2 {
			return nil
		}
		seen[at] = 1
		for on := range g.nodes[at].Outputs {
			e, ok := g.edges[edgeKey{at, on}]
			if !ok {
				return fmt.Errorf("missing edge %s / %s", at, on)
			}
			if err := visit(e.To); err != nil {
				return err
			}
		}
		seen[at] = 2
		return nil
	}
	if err := visit("Idle"); err != nil {
		return nil, err
	}
	if len(seen) != len(g.nodes) {
		return nil, fmt.Errorf("unreachable phase")
	}
	return g, nil
}

type accepted struct {
	receipt string
	handoff Handoff
}

type Run struct {
	mu         sync.Mutex
	graph      *Graph
	at, status string
	pending    Command
	consumed   map[Address]accepted
	history    []Handoff
}

func (g *Graph) Start(run string) (*Run, error) {
	if run == "" {
		return nil, fmt.Errorf("missing run ID")
	}
	r := &Run{graph: g, at: "Idle", consumed: map[Address]accepted{}}
	r.pending.ID = Address{g.scope, run, g.nodes["Idle"].name, 1, 1}
	_, err := r.commit(Result{Decision: "advance"}, "entry")
	return r, err
}

func (r *Run) State() (phase, status string, cmd Command) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.at, r.status, r.pending.copy()
}

func (c Command) copy() Command {
	c.Inputs = maps.Clone(c.Inputs)
	c.Operation = slices.Clone(c.Operation)
	return c
}

func (r *Run) Complete(id Address, raw json.RawMessage) (Handoff, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if prior, ok := r.consumed[id]; ok {
		if prior.receipt != string(raw) {
			return Handoff{}, fmt.Errorf("conflicting duplicate")
		}
		return prior.handoff.copy(), nil
	}
	if r.status != "waiting" || id != r.pending.ID {
		return Handoff{}, fmt.Errorf("stale or foreign attempt")
	}
	result, err := r.graph.nodes[r.at].action.Decode(r.pending.copy(), raw)
	if err != nil {
		return Handoff{}, err
	}
	return r.commit(result, string(raw))
}

// Retry requires independent evidence from the caller. Redispatch of a pending
// command uses State instead and must retain its ID.
func (r *Run) Retry(id Address, safe bool, max int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !safe || r.status != "waiting" || r.pending.ID != id || id.Attempt >= max {
		return fmt.Errorf("unsafe or exhausted retry")
	}
	r.pending.ID.Attempt++
	return nil
}

// commit is the only phase writer. Production needs durable CAS + transactional outbox.
func (r *Run) commit(result Result, receipt string) (Handoff, error) {
	e, ok := r.graph.edges[edgeKey{r.at, result.Decision}]
	if !ok {
		return Handoff{}, fmt.Errorf("no such outcome %s / %s", r.at, result.Decision)
	}
	id := r.pending.ID
	h, err := bind(id, result, r.graph.nodes[r.at].Outputs[e.On], e)
	if err != nil {
		return Handoff{}, err
	}
	next := r.graph.nodes[e.To]
	pending := Command{}
	status := "waiting"
	switch next.action.Control {
	case Success:
		status = "converged"
	case Failure:
		status = "failed"
	case Task:
		pending = Command{Address{id.Scope, id.Run, next.name, 1, 1}, slices.Clone(next.action.Operation), maps.Clone(h.Bindings)}
	default:
		return Handoff{}, fmt.Errorf("illegal target")
	}
	r.consumed[id] = accepted{receipt, h}
	r.history = append(r.history, h)
	r.at, r.status, r.pending = e.To, status, pending
	return h.copy(), nil
}
