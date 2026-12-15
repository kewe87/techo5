package serve

import "github.com/HuskerMinion/techo5/echod/pkg/addonapi"

// answers: which Home Assistant entities an answer is about, and their states, told to every add-on
// granted answer.entities. The device decides which ones and what of them may be told (lib/answerfilter);
// here they are only passed on.

// AnswerWanted is whether an add-on granted answer.entities is connected: without one the device need
// not read anything.
func (s *Server) AnswerWanted() bool { return len(s.answerAddons()) > 0 }

// Answer says which entities an answer is about.
func (s *Server) Answer(a addonapi.AnswerEntities) {
	if len(a.Entities) > addonapi.MaxAnswerEntities {
		a.Entities = a.Entities[:addonapi.MaxAnswerEntities]
	}
	for _, id := range s.answerAddons() {
		s.Emit(id, addonapi.EventAnswerEntities, a)
	}
}

// AnswerState says what state one of an answer's entities is in.
func (s *Server) AnswerState(st addonapi.AnswerState) {
	for _, id := range s.answerAddons() {
		s.Emit(id, addonapi.EventAnswerState, st)
	}
}

// answerAddons is the add-ons told of answers: granted both capabilities, with a connection that has said
// hello.
func (s *Server) answerAddons() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for id, a := range s.addons {
		if !a.grant.Has(addonapi.CapAnswerEntities) || !a.grant.Has(addonapi.CapVoiceEvents) {
			continue
		}
		for c := range a.conns {
			if c.greeted() {
				out = append(out, id)
				break
			}
		}
	}
	return out
}
