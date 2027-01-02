package main

// 2026 Rec Room room gameplay protocol over NGO NamedMessages. Ported from
// the MIT-licensed Tachyon server (src/rr_game.cpp, Copyright (c) 2026
// djdevin). The server relays the client's proxied events, merges room and
// player properties into a replayable state, and tracks the room master.
//
// Server -> client NamedMessage bodies start with a u16 kind: 2 = Dissonance,
// 4 = proxied event, 6 = room operation. Client -> server uses 1, 3 and 5.

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"sort"
	"time"
)

const (
	rrMaxRoomMessage       = 32 << 20
	rrMaxPlayers           = 32
	rrCacheLimit           = 32768
	rrCacheBytesLimit      = 32 * 1024 * 1024
	rrSenderCacheLimit     = 16384
	rrPropertyHistoryLimit = 4096
	rrPropertyHistoryBytes = 4 * 1024 * 1024
	rrMaxPropertyState     = 65536
	rrMaxPropertyBytes     = 4 * 1024 * 1024
	rrViewIDsPerPlayer     = 100000
	rrChunkLimit           = 16382
	rrMasterReclaimGrace   = 5 * time.Second
)

func rrFail(msg string) { panic(rrError{msg}) }

type rrError struct{ msg string }

func (e rrError) Error() string { return e.msg }

// rrCatch runs fn and turns an rrFail panic into an error.
func rrCatch(fn func()) (err error) {
	defer func() {
		if v := recover(); v != nil {
			if e, ok := v.(rrError); ok {
				err = errors.New(e.msg)
			} else {
				panic(v)
			}
		}
	}()
	fn()
	return nil
}

type rrReader struct {
	data            []byte
	p               int
	collectionLimit uint32
}

func (r *rrReader) require(n int) {
	if n < 0 || r.p+n > len(r.data) {
		rrFail("truncated room data")
	}
}

func (r *rrReader) u8() byte {
	r.require(1)
	v := r.data[r.p]
	r.p++
	return v
}

func (r *rrReader) u16() uint16 {
	r.require(2)
	v := binary.LittleEndian.Uint16(r.data[r.p:])
	r.p += 2
	return v
}

func (r *rrReader) u32() uint32 {
	r.require(4)
	v := binary.LittleEndian.Uint32(r.data[r.p:])
	r.p += 4
	return v
}

func (r *rrReader) u64() uint64 {
	r.require(8)
	v := binary.LittleEndian.Uint64(r.data[r.p:])
	r.p += 8
	return v
}

func (r *rrReader) take(n int) []byte {
	r.require(n)
	b := append([]byte(nil), r.data[r.p:r.p+n]...)
	r.p += n
	return b
}

func (r *rrReader) text() []byte {
	n := r.u32()
	if n > 256 {
		rrFail("room string too long")
	}
	return r.take(int(n) * 2)
}

func (r *rrReader) count() uint32 {
	n := r.u32()
	limit := r.collectionLimit
	if limit == 0 {
		limit = 4096
	}
	if n > limit {
		rrFail("property collection too large")
	}
	return n
}

func (r *rrReader) skip(depth int, typ int) {
	if depth > 16 {
		rrFail("property nesting too deep")
	}
	if typ < 0 || typ == 1 {
		typ = int(r.u8())
	}
	var n int
	switch typ {
	case 0:
		return
	case 4, 5, 6:
		n = 1
	case 7, 8, 9:
		n = 2
	case 10, 11, 14, 44:
		n = 4
	case 12, 13, 15:
		n = 8
	case 16:
		n = int(r.count()) * 2
	case 24, 25, 50:
		n = int(r.count())
	case 18, 19, 57:
		n = 12
	case 21, 22, 58, 42:
		n = 16
	case 47:
		n = 38
	case 48:
		present := r.u8()
		if present > 1 {
			rrFail("object transform variant")
		}
		if present == 1 {
			n = 33
		}
	case 51:
		c := r.count()
		for ; c > 0; c-- {
			n = int(r.count()) * 2
			r.require(n)
			r.p += n
		}
		n = 12
	case 2, 3:
		c := r.u32()
		element := int(r.u8())
		limit := r.collectionLimit
		if limit == 0 {
			limit = 4096
		}
		if element == 0 {
			if c > limit {
				if c > 0 {
					r.skip(depth+1, element)
				}
				rrFail("array longer than the payload")
			}
		} else if int64(c) > int64(len(r.data)-r.p) {
			if c > 0 {
				r.skip(depth+1, element)
			}
			rrFail("array longer than the payload")
		}
		for ; c > 0; c-- {
			r.skip(depth+1, element)
		}
		return
	case 52:
		c := r.count()
		for ; c > 0; c-- {
			r.skip(depth+1, -1)
			r.skip(depth+1, -1)
		}
		return
	default:
		rrFail("opaque property type")
	}
	r.require(n)
	r.p += n
}

// skipEventValue steps over one value of an event payload. Instantiate data
// nests two shapes the property reader does not size: type 55 (a self-typed
// dictionary) and a typed array whose element type is 1 (each element carries
// its own type byte).
func skipEventValue(r *rrReader, typ byte, depth int) {
	if depth > 8 {
		rrFail("event value nested too deep")
	}
	if typ == 55 {
		c := r.u32()
		if int64(c) > int64(len(r.data)-r.p)/2 {
			rrFail("dictionary longer than the payload")
		}
		for i := uint32(0); i < c*2; i++ {
			skipEventValue(r, r.u8(), depth+1)
		}
		return
	}
	if typ == 2 || typ == 3 {
		at := r.p
		c := r.u32()
		if r.u8() == 1 {
			if int64(c) > int64(len(r.data)-r.p) {
				rrFail("array longer than the payload")
			}
			for ; c > 0; c-- {
				skipEventValue(r, r.u8(), depth+1)
			}
			return
		}
		r.p = at
	}
	r.skip(0, int(typ))
}

type rrPlayer struct {
	id         uint64
	account    int32
	name       []byte // UTF-16LE without a length prefix
	platform   []byte
	properties []byte
	seq        uint64
}

type rrEvent struct {
	event    byte
	delivery byte
	cache    byte
	receiver byte
	targets  []int32
	data     []byte
}

type rrDictEntry struct {
	key, value, end uint32
}

type rrOpaque struct {
	owner   uint64
	payload []byte
	hash    uint64
}

type rrCached struct {
	peer     uint64
	sender   int32
	index    int32
	req      rrEvent
	entries  []rrDictEntry
	byMaster bool
}

type rrPropState struct {
	values map[string][]byte
	total  int
}

func newRRPropState() *rrPropState {
	return &rrPropState{values: map[string][]byte{}}
}

func (s *rrPropState) size() int {
	if s == nil {
		return 0
	}
	return len(s.values)
}

func (s *rrPropState) merge(data []byte) error {
	changes := map[string][]byte{}
	err := rrCatch(func() {
		r := &rrReader{data: data}
		if r.u8() != 52 {
			rrFail("not a dictionary")
		}
		count := r.count()
		for ; count > 0; count-- {
			start := r.p
			r.skip(0, -1)
			key := string(data[start:r.p])
			start = r.p
			r.skip(0, -1)
			changes[key] = append([]byte(nil), data[start:r.p]...)
		}
		if r.p != len(data) {
			rrFail("trailing property bytes")
		}
	})
	if err != nil {
		return err
	}
	countDelta := 0
	bytesTotal := s.total
	for k, v := range changes {
		if old, ok := s.values[k]; ok {
			countDelta--
			bytesTotal -= len(k) + len(old)
		}
		if !(len(v) == 1 && v[0] == 0) {
			countDelta++
			bytesTotal += len(k) + len(v)
		}
	}
	if s.size()+countDelta > rrMaxPropertyState || bytesTotal > rrMaxPropertyBytes {
		return errors.New("property state full")
	}
	for k, v := range changes {
		if len(v) == 1 && v[0] == 0 {
			delete(s.values, k)
		} else {
			s.values[k] = v
		}
	}
	s.total = bytesTotal
	return nil
}

func (s *rrPropState) erase(key []byte) bool {
	if s == nil {
		return false
	}
	k := string(key)
	old, ok := s.values[k]
	if !ok {
		return false
	}
	s.total -= len(k) + len(old)
	delete(s.values, k)
	return true
}

func (s *rrPropState) chunks() ([][]byte, error) {
	if s == nil || len(s.values) == 0 {
		return nil, nil
	}
	keys := make([]string, 0, len(s.values))
	for k := range s.values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out [][]byte
	var b []byte
	var count uint32
	flush := func() {
		if count == 0 {
			return
		}
		binary.LittleEndian.PutUint32(b[1:5], count)
		out = append(out, b)
		b = nil
		count = 0
	}
	for _, k := range keys {
		v := s.values[k]
		if len(k)+len(v)+5 > rrChunkLimit {
			return nil, errors.New("property entry exceeds snapshot limit")
		}
		if len(b) > 0 && len(b)+len(k)+len(v) > rrChunkLimit {
			flush()
		}
		if count == 0 {
			b = []byte{52, 0, 0, 0, 0}
		}
		b = append(b, k...)
		b = append(b, v...)
		count++
	}
	flush()
	return out, nil
}

func rrPutText(b, s []byte) []byte {
	b = binary.LittleEndian.AppendUint32(b, uint32(len(s)/2))
	return append(b, s...)
}

func rrPutU64(b []byte, v uint64) []byte { return binary.LittleEndian.AppendUint64(b, v) }
func rrPutI32(b []byte, v int32) []byte  { return binary.LittleEndian.AppendUint32(b, uint32(v)) }

func rrWritePlayer(b []byte, p *rrPlayer) []byte {
	b = rrPutU64(b, p.id)
	mask := byte(7)
	if len(p.properties) > 0 {
		mask = 15
	}
	b = append(b, mask)
	b = rrPutText(b, p.name)
	b = rrPutI32(b, p.account)
	b = rrPutText(b, p.platform)
	return append(b, p.properties...)
}

func rrPropertyPacket(owner uint64, props []byte) []byte {
	op := byte(102)
	if owner != 0 {
		op = 103
	}
	b := []byte{6, 0, op}
	if owner != 0 {
		b = rrPutU64(b, owner)
		b = append(b, 8)
	} else {
		b = append(b, 4)
	}
	return append(b, props...)
}

func rrSubscriberCountPacket(total int64) []byte {
	props := []byte{52}
	props = binary.LittleEndian.AppendUint32(props, 1)
	props = append(props, 16)
	props = binary.LittleEndian.AppendUint32(props, 8)
	for _, ch := range []byte("rrSubCnt") {
		props = append(props, ch, 0)
	}
	props = append(props, 12)
	props = binary.LittleEndian.AppendUint64(props, uint64(total))
	return rrPropertyPacket(0, props)
}

func rrForwardEvent(e rrEvent, sender, index int32) []byte {
	b := []byte{4, 0}
	b = rrPutI32(b, sender)
	b = append(b, e.event)
	b = rrPutI32(b, index)
	return append(b, e.data...)
}

type rrRosterEntry struct {
	id     uint64
	player rrPlayer
}

func rrJoinResponse(master uint64, roster []rrRosterEntry, props []byte) []byte {
	b := []byte{6, 0, 101, 1, 3}
	if len(props) > 0 {
		b[4] = 7
	}
	b = rrPutU64(b, master)
	b = rrPutI32(b, int32(len(roster)))
	sort.Slice(roster, func(i, j int) bool { return roster[i].id < roster[j].id })
	for i := range roster {
		b = rrWritePlayer(b, &roster[i].player)
	}
	return append(b, props...)
}

func rrReadJoin(data []byte, id uint64, account string) (*rrPlayer, error) {
	var p *rrPlayer
	err := rrCatch(func() {
		r := &rrReader{data: data}
		if r.u8() != 100 || id == 0 || id > math.MaxInt32 {
			rrFail("invalid room join identity")
		}
		a := atoiSafe(account)
		if a < 1 || a > math.MaxInt32 {
			rrFail("invalid account")
		}
		p = &rrPlayer{id: id, account: int32(a), name: r.text(), platform: r.text()}
		if len(data)-r.p > rrMaxRoomMessage {
			rrFail("player properties too large")
		}
		p.properties = r.take(len(data) - r.p)
	})
	return p, err
}

func rrReadEvent(data []byte) (rrEvent, error) {
	var e rrEvent
	err := rrCatch(func() {
		if len(data) < 6 || len(data) > rrMaxRoomMessage {
			rrFail("event size")
		}
		r := &rrReader{data: data}
		e.event = r.u8()
		e.delivery = r.u8()
		e.cache = r.u8()
		targets := r.u8()
		if e.delivery > 3 || targets > 1 {
			rrFail("event header")
		}
		if targets != 0 {
			n := r.u32()
			if n < 1 || n > 32 {
				rrFail("event target count")
			}
			e.targets = make([]int32, 0, n)
			for ; n > 0; n-- {
				e.targets = append(e.targets, int32(r.u32()))
			}
		}
		e.receiver = r.u8()
		if e.receiver > 2 ||
			(e.cache != 0 && e.cache != 4 && e.cache != 5 && e.cache != 6 && e.cache != 7) ||
			r.p == len(data) {
			rrFail("unsupported event options")
		}
		e.data = r.take(len(data) - r.p)
	})
	return e, err
}

func rrEventDictionary(data []byte) []rrDictEntry {
	var out []rrDictEntry
	if len(data) < 5 || data[0] != 52 {
		return out
	}
	_ = rrCatch(func() {
		r := &rrReader{data: data, collectionLimit: 1 << 24}
		r.p = 1
		n := r.u32()
		if n > 64 {
			out = make([]rrDictEntry, 0, 64)
		} else {
			out = make([]rrDictEntry, 0, n)
		}
		for ; n > 0 && r.p < len(data); n-- {
			e := rrDictEntry{key: uint32(r.p)}
			skipEventValue(r, r.u8(), 0)
			e.value = uint32(r.p)
			skipEventValue(r, r.u8(), 0)
			e.end = uint32(r.p)
			out = append(out, e)
		}
	})
	return out
}

func rrReadDictInt(data []byte, want byte) (int32, bool) {
	var out int32
	found := false
	if len(data) < 5 || data[0] != 52 {
		return 0, false
	}
	_ = rrCatch(func() {
		r := &rrReader{data: data, collectionLimit: 1 << 24}
		r.p = 1
		n := r.u32()
		for ; n > 0; n-- {
			kt := r.u8()
			if kt != 4 && kt != 5 && kt != 6 {
				rrFail("not an int-keyed dictionary")
			}
			key := r.u8()
			vt := r.u8()
			if key == want {
				if vt == 10 {
					out = int32(r.u32())
					found = true
				}
				rrFail("done")
			}
			skipEventValue(r, vt, 0)
		}
	})
	return out, found
}

func rrRemovalMatches(e rrEvent, filter []rrDictEntry, item *rrCached) bool {
	if len(filter) == 0 || len(item.entries) == 0 {
		return bytes.Equal(item.req.data, e.data)
	}
	for _, f := range filter {
		fk := e.data[f.key:f.value]
		fv := e.data[f.value:f.end]
		found := false
		for _, c := range item.entries {
			if c.value-c.key == uint32(len(fk)) && c.end-c.value == uint32(len(fv)) &&
				bytes.Equal(fk, item.req.data[c.key:c.value]) &&
				bytes.Equal(fv, item.req.data[c.value:c.end]) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// rrHasProtectedKey reports a room-property dictionary touching a key the
// service itself owns: Photon GamePropertyKey 245..255 (MasterClientId = 248)
// and Rec Room's HasDedicatedMaster 87.
func rrHasProtectedKey(dict []byte) bool {
	found := false
	if len(dict) < 5 || dict[0] != 52 {
		return false
	}
	_ = rrCatch(func() {
		r := &rrReader{data: dict}
		if r.u8() != 52 {
			return
		}
		count := r.count()
		for ; count > 0; count-- {
			typ := int(r.u8())
			if typ == 4 || typ == 5 || typ == 6 {
				k := r.u8()
				if k == 87 || k >= 245 {
					found = true
					rrFail("protected")
				}
			} else {
				r.skip(0, typ)
			}
			r.skip(0, -1)
		}
	})
	return found
}

func rrViewFieldKey(view int32, field string) []byte {
	text := []byte(field)
	digits := []byte{}
	for n := view; n > 0; n /= 10 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
	}
	if len(digits) == 0 {
		digits = []byte{'0'}
	}
	key := []byte{16}
	textLen := len(digits) + 1 + len(text)
	key = binary.LittleEndian.AppendUint32(key, uint32(textLen))
	for _, ch := range digits {
		key = append(key, ch, 0)
	}
	key = append(key, '.', 0)
	for _, ch := range text {
		key = append(key, ch, 0)
	}
	return key
}

type rrEventResult struct {
	recipients       int
	toSender         bool
	index            int32
	evicted          int
	removed          int
	revisionsDropped int
	masterReassigned uint64
}

type rrRoom struct {
	players        map[uint64]*rrPlayer
	cache          []*rrCached
	cachedBySender map[uint64]int
	properties     []rrOpaque
	propertyHashes map[uint64]bool
	states         map[uint64]*rrPropState
	index          int32
	cacheBytes     int
	propertyBytes  int
	historyFull    bool
	master         uint64
	masterSince    time.Time
	notServing     uint64
	nextSeq        uint64
}

type rrRooms struct {
	instances  map[int]*rrRoom
	membership map[uint64]int
	send       func(clientID uint64, payload []byte, reliable bool)
}

func rrNewRooms(send func(uint64, []byte, bool)) *rrRooms {
	return &rrRooms{
		instances:  map[int]*rrRoom{},
		membership: map[uint64]int{},
		send:       send,
	}
}

func (rs *rrRooms) roomFor(peer uint64) (*rrRoom, int, error) {
	instance, ok := rs.membership[peer]
	if !ok {
		return nil, 0, errors.New("room join required")
	}
	r := rs.instances[instance]
	if r == nil {
		return nil, 0, errors.New("room join required")
	}
	return r, instance, nil
}

func (rs *rrRooms) contains(peer uint64) bool {
	_, ok := rs.membership[peer]
	return ok
}

func (rs *rrRooms) instanceOf(peer uint64) int { return rs.membership[peer] }

func (rs *rrRooms) masterOf(instance int) uint64 {
	if r := rs.instances[instance]; r != nil {
		return r.master
	}
	return 0
}

func (rs *rrRooms) roomState(r *rrRoom, owner uint64) *rrPropState {
	st := r.states[owner]
	if st == nil {
		st = newRRPropState()
		r.states[owner] = st
	}
	return st
}

func rrPickReclaimSuccessor(r *rrRoom, stuck uint64) uint64 {
	spawned := func(id uint64) bool {
		for _, c := range r.cache {
			if c.peer == id && c.req.cache == 4 {
				return true
			}
		}
		return false
	}
	var best *rrPlayer
	bestSpawned := false
	for id, p := range r.players {
		if id == stuck || id == r.notServing {
			continue
		}
		s := spawned(id)
		if best == nil || (s && !bestSpawned) || (s == bestSpawned && p.seq < best.seq) {
			best = p
			bestSpawned = s
		}
	}
	if best == nil {
		return 0
	}
	return best.id
}

func (rs *rrRooms) reclaimMaster(stuck uint64) uint64 {
	instance, ok := rs.membership[stuck]
	if !ok {
		return 0
	}
	r := rs.instances[instance]
	if r == nil || r.master != stuck || len(r.players) < 2 ||
		time.Since(r.masterSince) < rrMasterReclaimGrace {
		return 0
	}
	successor := rrPickReclaimSuccessor(r, stuck)
	if successor == 0 {
		return 0
	}
	r.master = successor
	r.masterSince = time.Now()
	r.notServing = stuck
	announce := []byte{6, 0, 102, 1}
	announce = rrPutU64(announce, r.master)
	for _, p := range r.players {
		rs.send(p.id, announce, true)
	}
	return successor
}

func (rs *rrRooms) removeCached(r *rrRoom, pred func(*rrCached) bool) int {
	out := r.cache[:0]
	removed := 0
	for _, item := range r.cache {
		if !pred(item) {
			out = append(out, item)
			continue
		}
		removed++
		r.cacheBytes -= len(item.req.data)
		if r.cachedBySender[item.peer]--; r.cachedBySender[item.peer] <= 0 {
			delete(r.cachedBySender, item.peer)
		}
	}
	r.cache = out
	return removed
}

func rrDropViewRevision(r *rrRoom, view int32) bool {
	st := r.states[0]
	if st == nil {
		return false
	}
	return st.erase(rrViewFieldKey(view, "bdto"))
}

func rrReceives(r *rrRoom, e rrEvent, sender int32, target uint64) bool {
	if e.targets != nil {
		for _, t := range e.targets {
			if t == int32(target) {
				return true
			}
		}
		return false
	}
	if e.receiver == 0 {
		return target != uint64(uint32(sender))
	}
	return e.receiver == 1 || (e.receiver == 2 && target == r.master)
}

// rrJoin adds a player to a room instance, sends the join snapshot/replay,
// and announces the player to the other members.
func (rs *rrRooms) join(instance int, p rrPlayer, selfJoinControl bool) error {
	if instance == 0 || rs.contains(p.id) || p.id == 0 || p.id > math.MaxInt32 {
		return errors.New("invalid room membership")
	}
	r := rs.instances[instance]
	if r == nil {
		r = &rrRoom{
			players:        map[uint64]*rrPlayer{},
			cachedBySender: map[uint64]int{},
			propertyHashes: map[uint64]bool{},
			states:         map[uint64]*rrPropState{},
			masterSince:    time.Now(),
		}
		rs.instances[instance] = r
	}
	if len(r.players) >= rrMaxPlayers {
		return errors.New("room full")
	}
	for _, other := range r.players {
		if other.account == p.account {
			return errors.New("duplicate account")
		}
	}
	if len(r.players) == 0 {
		r.master = p.id
		r.masterSince = time.Now()
	}
	r.nextSeq++
	p.seq = r.nextSeq
	pc := p
	pc.name = append([]byte(nil), p.name...)
	pc.platform = append([]byte(nil), p.platform...)
	pc.properties = append([]byte(nil), p.properties...)
	r.players[p.id] = &pc
	rs.membership[p.id] = instance

	roomChunks, _ := r.states[0].chunks()
	inlined := map[uint64]bool{}
	roster := make([]rrRosterEntry, 0, len(r.players))
	for id, member := range r.players {
		rec := *member
		rec.name = append([]byte(nil), member.name...)
		rec.platform = append([]byte(nil), member.platform...)
		rec.properties = append([]byte(nil), member.properties...)
		if st := r.states[id]; st != nil && st.size() > 0 {
			merged := newRRPropState()
			ok := true
			if len(member.properties) > 0 {
				ok = merged.merge(member.properties) == nil
			}
			if ok {
				if chunks, err := st.chunks(); err == nil {
					for _, c := range chunks {
						if merged.merge(c) != nil {
							ok = false
							break
						}
					}
				} else {
					ok = false
				}
			}
			if ok {
				if all, err := merged.chunks(); err == nil && len(all) == 1 {
					rec.properties = all[0]
					inlined[id] = true
				}
			}
		}
		roster = append(roster, rrRosterEntry{id: id, player: rec})
	}
	var joinedProps []byte
	if len(roomChunks) == 1 {
		joinedProps = roomChunks[0]
	}
	rs.send(p.id, rrJoinResponse(r.master, roster, joinedProps), true)
	if len(roomChunks) > 1 {
		for _, c := range roomChunks {
			rs.send(p.id, rrPropertyPacket(0, c), true)
		}
	}
	for owner, st := range r.states {
		if owner == 0 || inlined[owner] {
			continue
		}
		if chunks, err := st.chunks(); err == nil {
			for _, c := range chunks {
				rs.send(p.id, rrPropertyPacket(owner, c), true)
			}
		}
	}
	for _, prop := range r.properties {
		rs.send(p.id, prop.payload, true)
	}
	for _, item := range r.cache {
		if !rrReceives(r, item.req, item.sender, p.id) {
			continue
		}
		sender := item.sender
		if item.req.cache == 5 && (r.players[item.peer] == nil || (item.byMaster && item.peer != r.master)) {
			sender = int32(r.master)
		}
		rs.send(p.id, rrForwardEvent(item.req, sender, item.index), true)
	}
	if selfJoinControl {
		rs.send(p.id, []byte{6, 0, 7}, true)
	}
	joined := []byte{6, 0, 104}
	joined = rrWritePlayer(joined, &pc)
	for id := range r.players {
		if id != p.id {
			rs.send(id, joined, true)
		}
	}
	return nil
}

func (rs *rrRooms) leave(peer uint64) {
	instance, ok := rs.membership[peer]
	if !ok {
		return
	}
	r := rs.instances[instance]
	if r == nil {
		delete(rs.membership, peer)
		return
	}
	delete(rs.membership, peer)
	delete(r.players, peer)
	delete(r.states, peer)
	rs.removeCached(r, func(item *rrCached) bool {
		return item.peer == peer && item.req.cache == 4
	})
	props := r.properties[:0]
	for _, item := range r.properties {
		if item.owner == peer {
			r.propertyBytes -= len(item.payload)
			delete(r.propertyHashes, item.hash)
			continue
		}
		props = append(props, item)
	}
	r.properties = props
	if len(r.players) == 0 {
		delete(rs.instances, instance)
		return
	}
	changed := r.master == peer
	if changed {
		var oldest *rrPlayer
		for _, p := range r.players {
			if oldest == nil || p.seq < oldest.seq {
				oldest = p
			}
		}
		r.master = oldest.id
	}
	left := []byte{6, 0, 105}
	left = rrPutU64(left, peer)
	left = append(left, 0)
	for _, p := range r.players {
		rs.send(p.id, left, true)
	}
	if changed {
		r.masterSince = time.Now()
		announce := []byte{6, 0, 102, 1}
		announce = rrPutU64(announce, r.master)
		for _, p := range r.players {
			rs.send(p.id, announce, true)
		}
	}
}

func (rs *rrRooms) properties(peer uint64, data []byte) (int, error) {
	r, _, err := rs.roomFor(peer)
	if err != nil {
		return 0, err
	}
	if len(data) < 7 || len(data) > rrMaxRoomMessage {
		return 0, errors.New("property update size")
	}
	read := &rrReader{data: data}
	op := read.u8()
	var owner uint64
	if err := rrCatch(func() {
		if op == 102 {
			mask := read.u8()
			if mask == 9 {
				if len(data) != 18 {
					rrFail("master change size")
				}
				target := read.u64()
				previous := read.u64()
				if r.players[target] == nil {
					rrFail("master change to non-member")
				}
				announce := []byte{6, 0, 102, 1}
				if previous == r.master && target != r.master {
					r.master = target
					r.masterSince = time.Now()
					announce = rrPutU64(announce, r.master)
					for _, p := range r.players {
						rs.send(p.id, announce, true)
					}
					rrFail("changed")
				}
				if target == r.master {
					rrFail("same")
				}
				announce = rrPutU64(announce, r.master)
				rs.send(peer, announce, true)
				rrFail("mismatch")
			}
			if mask != 4 {
				rrFail("protected room fields")
			}
		} else if op == 103 {
			owner = read.u64()
			mask := read.u8()
			if owner != peer || mask == 0 || mask&^(byte(1|8)) != 0 {
				rrFail("protected player fields")
			}
			if mask&1 != 0 {
				renamed := read.text()
				if p := r.players[peer]; p != nil {
					p.name = renamed
				}
			}
			if mask&8 == 0 {
				if read.p != len(data) {
					rrFail("player record trailing bytes")
				}
				update := append([]byte{6, 0}, data...)
				for _, p := range r.players {
					rs.send(p.id, update, true)
				}
				rrFail("renamed")
			}
		} else {
			rrFail("property operation")
		}
		if read.p == len(data) || data[read.p] != 52 {
			rrFail("property dictionary required")
		}
		if op == 102 && rrHasProtectedKey(data[read.p:]) {
			rrFail("protected room property key")
		}
	}); err != nil {
		switch err.Error() {
		case "changed":
			return 3, nil
		case "same":
			return 0, nil
		case "mismatch":
			return 4, nil
		case "renamed":
			return 0, nil
		default:
			return 0, err
		}
	}
	update := append([]byte{6, 0}, data...)
	dropped := 0
	hash := xxHash64(update, 0) ^ (owner * 0x9E3779B97F4A7C15)
	st := rs.roomState(r, owner)
	mergeErr := st.merge(data[read.p:])
	if mergeErr != nil && mergeErr.Error() == "property state full" {
		return 0, mergeErr
	}
	merged := mergeErr == nil
	if !merged && !r.propertyHashes[hash] {
		if len(r.properties) >= rrPropertyHistoryLimit || r.propertyBytes+len(update) > rrPropertyHistoryBytes {
			// History is a replay aid for late joiners; the live room must keep
			// receiving updates even when it is full, so forward without storing.
			dropped = 1
			if r.historyFull {
				dropped = 2
			}
			r.historyFull = true
		} else {
			r.properties = append(r.properties, rrOpaque{owner: owner, payload: update, hash: hash})
			r.propertyHashes[hash] = true
			r.propertyBytes += len(update)
		}
	}
	for _, p := range r.players {
		rs.send(p.id, update, true)
	}
	return dropped, nil
}

func (rs *rrRooms) event(peer uint64, e rrEvent, reliable bool) (rrEventResult, error) {
	var result rrEventResult
	r, _, err := rs.roomFor(peer)
	if err != nil {
		return result, err
	}
	sender := int32(peer)
	if e.event == 110 || e.event == 111 {
		return result, nil // event broadcasting not enabled
	}
	if e.cache == 7 {
		result.removed = rs.removeCached(r, func(item *rrCached) bool {
			return item.req.cache == 4 && r.players[item.peer] == nil
		})
		return result, nil
	}
	if e.cache == 6 {
		everything := len(e.data) == 1 && e.data[0] == 0
		var filter []rrDictEntry
		if !everything {
			filter = rrEventDictionary(e.data)
			if len(e.data) >= 5 && e.data[0] == 52 && binary.LittleEndian.Uint32(e.data[1:]) == 0 {
				everything = true
			}
		}
		var gone []int32
		result.removed = rs.removeCached(r, func(item *rrCached) bool {
			if e.event != 0 && item.req.event != e.event {
				return false
			}
			if e.targets != nil {
				found := false
				for _, t := range e.targets {
					if t == item.sender {
						found = true
						break
					}
				}
				if !found {
					return false
				}
			}
			if !everything && !rrRemovalMatches(e, filter, item) {
				return false
			}
			if item.req.event == 29 {
				if view, ok := rrReadDictInt(item.req.data, 8); ok {
					gone = append(gone, view)
				}
			}
			return true
		})
		for _, view := range gone {
			if rrDropViewRevision(r, view) {
				result.revisionsDropped++
			}
		}
		return result, nil
	}
	if e.targets == nil && e.receiver == 2 && peer == r.master {
		if successor := rs.reclaimMaster(peer); successor != 0 {
			result.masterReassigned = successor
		}
	}
	if e.event == 32 {
		if view, ok := rrReadDictInt(e.data, 0); ok {
			if rrDropViewRevision(r, view) {
				result.revisionsDropped++
			}
		}
	}
	var index int32
	cacheIt := e.cache == 4 || e.cache == 5
	if cacheIt && r.cachedBySender[peer] >= rrSenderCacheLimit {
		cacheIt = false
	}
	if cacheIt && len(e.data) > rrCacheBytesLimit {
		cacheIt = false
	}
	if cacheIt {
		if r.index == math.MaxInt32 {
			return result, errors.New("event cache index exhausted")
		}
		for len(r.cache) > 0 && (len(r.cache) >= rrCacheLimit || r.cacheBytes+len(e.data) > rrCacheBytesLimit) {
			front := r.cache[0]
			r.cacheBytes -= len(front.req.data)
			if r.cachedBySender[front.peer]--; r.cachedBySender[front.peer] <= 0 {
				delete(r.cachedBySender, front.peer)
			}
			r.cache = r.cache[1:]
			result.evicted++
		}
		r.index++
		index = r.index
		r.cache = append(r.cache, &rrCached{
			peer:     peer,
			sender:   sender,
			index:    index,
			req:      e,
			entries:  rrEventDictionary(e.data),
			byMaster: peer == r.master,
		})
		r.cacheBytes += len(e.data)
		r.cachedBySender[peer]++
	}
	result.index = index
	msg := rrForwardEvent(e, sender, index)
	for id := range r.players {
		if rrReceives(r, e, sender, id) {
			rs.send(id, msg, reliable)
			result.recipients++
			if id == peer {
				result.toSender = true
			}
		}
	}
	return result, nil
}
