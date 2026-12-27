package ai

import (
	"crypto/sha256"
	"encoding/json"
	"time"

	"github.com/godwit-email/godwit/internal/acp"
)

const acpIdleTimeout = 5 * time.Minute
const maxIdleACP = 3

// A slot is leased to one run or holds an idle process (never both).
// Forgetting a leased slot prevents its return without interrupting a run.
type acpSlot struct {
	in     *instance
	policy uint64
	key    [32]byte
	idle   *acp.Session
	timer  *time.Timer
	since  time.Time
}

// Only digests are retained by the engine. Include the exact fitted transcript
// so rewinds, compaction and failed commits all force a fresh conversation.
func acpKey(req Request, tools []acp.Tool, turns []acpBlock) [32]byte {
	b, err := json.Marshal([]any{req.Model.ACP, req.Model.Model, req.Effort, tools, turns})
	if err != nil {
		return [32]byte{}
	}
	return sha256.Sum256(b)
}

func (e *Engine) takeACP(id string, slot *acpSlot, prefix [32]byte) *acp.Session {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || e.insts[slot.in.cfg.ServiceID] != slot.in {
		return nil
	}
	if e.acp == nil {
		e.acp = make(map[string]*acpSlot)
	}
	old := e.acp[id]
	e.acp[id] = slot
	if old == nil || old.idle == nil {
		return nil
	}
	old.timer.Stop()
	if old.in == slot.in && old.policy == slot.policy && slot.policy == e.Masker.Revision() &&
		old.key == prefix && prefix != [32]byte{} && old.idle.Alive() {
		return old.idle
	}
	go old.idle.Close()
	return nil
}

func (e *Engine) returnACP(id string, slot *acpSlot, session *acp.Session, key [32]byte) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.acp[id] != slot {
		return false
	}
	if session == nil || key == [32]byte{} || slot.policy != e.Masker.Revision() || !session.Alive() {
		delete(e.acp, id)
		return false
	}
	n := 0
	oldest := ""
	for k, v := range e.acp {
		if v.idle != nil {
			n++
			if oldest == "" || v.since.Before(e.acp[oldest].since) {
				oldest = k
			}
		}
	}
	if n >= maxIdleACP {
		e.dropACPLocked(oldest)
	}
	slot.key, slot.idle, slot.since = key, session, time.Now()
	slot.timer = time.AfterFunc(acpIdleTimeout, func() { e.expireACP(id, slot) })
	return true
}

func (e *Engine) expireACP(id string, slot *acpSlot) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.acp[id] == slot {
		e.dropACPLocked(id)
	}
}

func (e *Engine) dropACPLocked(id string) {
	slot := e.acp[id]
	delete(e.acp, id)
	if slot != nil && slot.idle != nil {
		slot.timer.Stop()
		go slot.idle.Close()
	}
}

func (e *Engine) dropInstanceACPLocked(in *instance) {
	for id, v := range e.acp {
		if v.in == in {
			e.dropACPLocked(id)
		}
	}
}

// ForgetSession discards agent context when a conversation is deleted or reset.
func (e *Engine) ForgetSession(id string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.dropACPLocked(id)
}
