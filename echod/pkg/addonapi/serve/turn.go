package serve

import (
	"slices"

	"github.com/HuskerMinion/techo5/echod/pkg/addonapi"
)

// Turn styles from add-ons (turn1, addonapi/turn.go): an add-on's frames (turn.frame) and its pack
// (turn.pack), kept in RAM only, under the server's mu, and let go with its last connection. The
// display reads the pack and the frames' bytes (TurnPack), decodes them off its draw path once, and
// is told when they change (Turn.TurnChanged).

// Turn is the display's side of add-on turn styles.
type Turn interface {
	// TurnChanged is the add-on's pack set, or gone with its frames (TurnPack answers false then).
	TurnChanged(id string)
}

// TurnShaders is the part of the display's side that knows drawing programs (turn3, a fork extension),
// which a Turn may have as well: a sink without it answers every turn.shader with "frames".
type TurnShaders interface {
	// TurnShaderPut is told of a shader the add-on put, after it passed the checks, and answers what this
	// device would draw it with: addonapi.TurnDrawsGPU or addonapi.TurnDrawsFrames. It is called outside
	// the server's lock.
	TurnShaderPut(id, name string, cost addonapi.Cost) string
}

// turnStore is one add-on's frames, shaders and pack.
type turnStore struct {
	frames  map[string]*keptImage
	used    int
	shaders map[string]*keptShader
	pack    *addonapi.TurnPack
	gen     uint64 // goes up with every change, so the display decodes again
}

// keptShader is a shader the add-on put: its source, the frames it reads, and what it was found to cost.
type keptShader struct {
	source   string
	textures []string
	cost     addonapi.Cost
}

// readsFrame is whether a shader the pack names reads the frame. Under the server's mu.
func (st *turnStore) readsFrame(name string) bool {
	for _, n := range st.pack.ShaderNames() {
		if k := st.shaders[n]; k != nil && slices.Contains(k.textures, name) {
			return true
		}
	}
	return false
}

// dockParams holds the phases of p to the fewer params a shader that reads dock or fade is given (turn4),
// with the shader name as source where it is being put. Under the server's mu.
func (st *turnStore) dockParams(p *addonapi.TurnPack, name, source string) error {
	if p == nil {
		return nil
	}
	for phase, ph := range p.Phases {
		if ph.Shader == nil || len(ph.Shader.Params) <= addonapi.MaxDockShaderParams {
			continue
		}
		src := source
		if k := st.shaders[ph.Shader.Name]; ph.Shader.Name != name {
			if k == nil {
				continue
			}
			src = k.source
		}
		if addonapi.ShaderDocks(src) {
			return bad("the %s phase gives the shader %q %d params, and one that reads dock or fade is given at most %d", phase, ph.Shader.Name, len(ph.Shader.Params), addonapi.MaxDockShaderParams)
		}
	}
	return nil
}

// TurnFrames is a pack and the bytes of every frame it names, by name, with a key that names each
// frame's bytes (the same bytes, the same key), as the display reads them. Shaders are the drawing
// programs the add-on put, by name, and ShaderFrames the frames they read that the pack does not name.
type TurnFrames struct {
	Pack         addonapi.TurnPack
	Frames       map[string]TurnFrameBytes
	Shaders      map[string]TurnShaderData
	ShaderFrames map[string]TurnFrameBytes
	Gen          uint64
}

// TurnShaderData is one shader as the display reads it: the source, which passed addonapi.ValidTurnShader,
// the names of the frames it reads as t0, t1 and so on, and its cost.
type TurnShaderData struct {
	Source   string
	Textures []string
	Cost     addonapi.Cost
}

// TurnFrameBytes is one frame's bytes and their key. The bytes are never changed once kept.
type TurnFrameBytes struct {
	Data []byte
	Key  string
}

// SetTurn gives the server the display's side of turn styles; nil (a Dot, for now) answers the turn
// ops unavailable.
func (s *Server) SetTurn(t Turn) {
	s.mu.Lock()
	s.turn = t
	s.mu.Unlock()
}

// turnOp answers turn.frame, turn.shader, turn.pack and turn.clear.
func (s *Server) turnOp(a *addon, req addonapi.Request) (any, error) {
	s.mu.Lock()
	sink := s.turn
	s.mu.Unlock()
	if sink == nil {
		return nil, addonapi.Errorf(addonapi.CodeUnavailable, "this device has no turn screen for an add-on's look")
	}
	switch req.Op {
	case addonapi.OpTurnFrame:
		var f addonapi.TurnFrame
		if err := args(req, &f); err != nil {
			return nil, err
		}
		if !addonapi.ValidName(f.Name) {
			return nil, bad("a turn frame's name %q is not a name (lowercase letters, digits and underscores, starting with a letter)", f.Name)
		}
		w, h, err := addonapi.TurnFrameDimensions(f.Data)
		if err != nil {
			return nil, err
		}
		cost := addonapi.ImageCost(w, h, len(f.Data))
		if s.NoTurnScreen {
			// Nothing on this device draws it: checked as any device checks it, and let go.
			return addonapi.ImageBudget{Budget: addonapi.MaxTurnBudget}, nil
		}
		s.mu.Lock()
		st := &a.turn
		if st.frames == nil {
			st.frames = map[string]*keptImage{}
		}
		old := st.frames[f.Name]
		if old == nil && len(st.frames) >= addonapi.MaxTurnFrames {
			s.mu.Unlock()
			return nil, addonapi.Errorf(addonapi.CodeTooLarge, "an add-on may have put %d turn frames at once", addonapi.MaxTurnFrames)
		}
		used := st.used + cost
		if old != nil {
			used -= old.cost
		}
		if used > addonapi.MaxTurnBudget {
			s.mu.Unlock()
			return nil, addonapi.Errorf(addonapi.CodeTooLarge,
				"the add-on's turn frames would take %d bytes of its %d with this one (%d, its pixels at four bytes each)",
				used, addonapi.MaxTurnBudget, cost)
		}
		st.frames[f.Name] = &keptImage{data: f.Data, cost: cost, key: imageKey(a.grant.ID, "t", f.Data)}
		st.used = used
		out := addonapi.ImageBudget{Used: st.used, Budget: addonapi.MaxTurnBudget}
		// A frame the pack shows changed: the display decodes again.
		changed := st.pack != nil && (containsName(st.pack.Names(), f.Name) || st.readsFrame(f.Name))
		if changed {
			st.gen++
		}
		s.mu.Unlock()
		if changed {
			sink.TurnChanged(a.grant.ID)
		}
		return out, nil

	case addonapi.OpTurnShader:
		return s.turnShader(a, sink, req)

	case addonapi.OpTurnPack:
		var p addonapi.TurnPack
		if err := args(req, &p); err != nil {
			return nil, err
		}
		s.mu.Lock()
		st := &a.turn
		has := func(n string) bool { return s.NoTurnScreen || st.frames[n] != nil }
		hasShader := func(n string) bool { return s.NoTurnScreen || st.shaders[n] != nil }
		if err := addonapi.ValidTurnPackShaders(&p, has, hasShader); err != nil {
			s.mu.Unlock()
			return nil, err
		}
		if err := st.dockParams(&p, "", ""); err != nil {
			s.mu.Unlock()
			return nil, err
		}
		st.pack = &p
		st.gen++
		s.mu.Unlock()
		sink.TurnChanged(a.grant.ID)
		return nil, nil

	case addonapi.OpTurnClear:
		s.mu.Lock()
		had := a.turn.pack != nil || len(a.turn.frames) > 0 || len(a.turn.shaders) > 0
		a.turn = turnStore{gen: a.turn.gen + 1}
		s.mu.Unlock()
		if had {
			sink.TurnChanged(a.grant.ID)
		}
		return nil, nil
	}
	return nil, addonapi.Errorf(addonapi.CodeUnknownOp, "there is no op %q", req.Op)
}

// turnShader answers turn.shader: it checks the shader as addonapi.ValidTurnShaderPut does, keeps it
// beside the add-on's frames, and says what this device would draw with it. The helper that would draw
// it on the GPU is not here yet, so unless the display's side says otherwise (TurnShaders) the answer is
// "frames": the phases that name it are drawn from their frames.
func (s *Server) turnShader(a *addon, sink Turn, req addonapi.Request) (any, error) {
	var t addonapi.TurnShader
	if err := args(req, &t); err != nil {
		return nil, err
	}
	// The frames are what is drawn where the program is not: turn.shader goes with turn.style, as the
	// catalog holds it to.
	if !a.grant.Has(addonapi.CapTurnStyle) {
		return nil, addonapi.Errorf(addonapi.CodeDenied, "%s needs the %s capability as well, which this add-on was not granted", req.Op, addonapi.CapTurnStyle)
	}
	cost, err := addonapi.ValidTurnShaderPut(t)
	if err != nil {
		return nil, err
	}
	out := addonapi.TurnShaderResult{Cost: cost.Total, Budget: addonapi.MaxShaderCost, Draws: addonapi.TurnDrawsFrames}
	if s.NoTurnScreen {
		// Nothing on this device draws it: checked as any device checks it, and let go.
		return out, nil
	}
	s.mu.Lock()
	st := &a.turn
	old := st.shaders[t.Name]
	if old == nil && len(st.shaders) >= addonapi.MaxTurnShaders {
		s.mu.Unlock()
		return nil, addonapi.Errorf(addonapi.CodeTooLarge, "an add-on may have put %d shaders at once", addonapi.MaxTurnShaders)
	}
	for _, n := range t.Textures {
		if st.frames[n] == nil {
			s.mu.Unlock()
			return nil, bad("the shader reads the frame %q, which the add-on has not put (turn.frame)", n)
		}
	}
	// The pictures of every shader, each once, as the chip keeps a copy of them.
	pics := map[string]bool{}
	for _, n := range t.Textures {
		pics[n] = true
	}
	for name, k := range st.shaders {
		if name == t.Name {
			continue
		}
		for _, n := range k.textures {
			pics[n] = true
		}
	}
	used := 0
	for n := range pics {
		if f := st.frames[n]; f != nil {
			used += f.cost
		}
	}
	if used > addonapi.MaxShaderTextureBudget {
		s.mu.Unlock()
		return nil, addonapi.Errorf(addonapi.CodeTooLarge,
			"the add-on's shaders would read %d bytes of pictures with this one, and at most %d is allowed (four bytes a pixel)",
			used, addonapi.MaxShaderTextureBudget)
	}
	if err := st.dockParams(st.pack, t.Name, t.Source); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	if st.shaders == nil {
		st.shaders = map[string]*keptShader{}
	}
	st.shaders[t.Name] = &keptShader{source: t.Source, textures: slices.Clone(t.Textures), cost: cost}
	// A shader a phase names, put again: the display reads it again.
	changed := st.pack != nil && slices.Contains(st.pack.ShaderNames(), t.Name)
	if changed {
		st.gen++
	}
	s.mu.Unlock()
	if ts, ok := sink.(TurnShaders); ok {
		if draws := ts.TurnShaderPut(a.grant.ID, t.Name, cost); draws == addonapi.TurnDrawsGPU || draws == addonapi.TurnDrawsFrames {
			out.Draws = draws
		}
	}
	if changed {
		sink.TurnChanged(a.grant.ID)
	}
	return out, nil
}

// turnDrop lets the add-on's pack, shaders and frames go, as its last connection closes or it stops. It
// gives them again after hello; until then its turns look Classic.
func (s *Server) turnDrop(a *addon) {
	s.mu.Lock()
	had := a.turn.pack != nil || len(a.turn.frames) > 0 || len(a.turn.shaders) > 0
	a.turn = turnStore{gen: a.turn.gen + 1}
	sink := s.turn
	s.mu.Unlock()
	if had && sink != nil {
		sink.TurnChanged(a.grant.ID)
	}
}

// TurnPack is the add-on's pack and the bytes of the frames it names, and whether it has one.
func (s *Server) TurnPack(id string) (TurnFrames, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.addons[id]
	if a == nil || a.turn.pack == nil {
		return TurnFrames{}, false
	}
	out := TurnFrames{Pack: *a.turn.pack, Frames: map[string]TurnFrameBytes{}, Gen: a.turn.gen}
	for _, n := range a.turn.pack.Names() {
		if k := a.turn.frames[n]; k != nil {
			out.Frames[n] = TurnFrameBytes{Data: k.data, Key: k.key}
		}
	}
	for _, n := range a.turn.pack.ShaderNames() {
		k := a.turn.shaders[n]
		if k == nil {
			continue
		}
		if out.Shaders == nil {
			out.Shaders, out.ShaderFrames = map[string]TurnShaderData{}, map[string]TurnFrameBytes{}
		}
		out.Shaders[n] = TurnShaderData{Source: k.source, Textures: slices.Clone(k.textures), Cost: k.cost}
		for _, tn := range k.textures {
			if _, named := out.Frames[tn]; named {
				continue
			}
			if f := a.turn.frames[tn]; f != nil {
				out.ShaderFrames[tn] = TurnFrameBytes{Data: f.data, Key: f.key}
			}
		}
	}
	return out, true
}

// TurnUsed is how much of addonapi.MaxTurnBudget the add-on's frames take now.
func (s *Server) TurnUsed(id string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if a := s.addons[id]; a != nil {
		return a.turn.used
	}
	return 0
}

func containsName(list []string, s string) bool { return slices.Contains(list, s) }
