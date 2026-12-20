package main

// Python-compatible random.Random (MT19937 with CPython's seeding and
// _randbelow/choice/shuffle/sample algorithms). RecRun's challenge rotation
// and store-row draws are pure functions of python random.Random(seed), so
// reproducing CPython's generator keeps those responses byte-identical.

const (
	mtN         = 624
	mtM         = 397
	mtMatrixA   = 0x9908b0df
	mtUpperMask = 0x80000000
	mtLowerMask = 0x7fffffff
)

type PyRandom struct {
	mt  [mtN]uint32
	idx int
}

// NewPyRandom seeds like random.Random(int_seed): init_by_array with the
// absolute seed split into little-endian 32-bit words (CPython _randomseed_
// for version 2; a seed of 0 uses key [0]).
func NewPyRandom(seed int64) *PyRandom {
	r := &PyRandom{idx: mtN + 1}
	r.seedInt(seed)
	return r
}

func (r *PyRandom) seedInt(seed int64) {
	var key []uint32
	s := seed
	if s < 0 {
		s = -s
	}
	if s == 0 {
		key = []uint32{0}
	} else {
		for s > 0 {
			key = append(key, uint32(s&0xffffffff))
			s >>= 32
		}
	}
	r.initGenrand(19650218)
	i, j := 1, 0
	for k := mtN; k > 0; k-- {
		r.mt[i] = (r.mt[i] ^ ((r.mt[i-1] ^ (r.mt[i-1] >> 30)) * 1664525)) + key[j] + uint32(j)
		i++
		j++
		if i >= mtN {
			r.mt[0] = r.mt[mtN-1]
			i = 1
		}
		if j >= len(key) {
			j = 0
		}
	}
	for k := mtN - 1; k > 0; k-- {
		r.mt[i] = (r.mt[i] ^ ((r.mt[i-1] ^ (r.mt[i-1] >> 30)) * 1566083941)) - uint32(i)
		i++
		if i >= mtN {
			r.mt[0] = r.mt[mtN-1]
			i = 1
		}
	}
	r.mt[0] = 0x80000000
	r.idx = mtN
}

func (r *PyRandom) initGenrand(s uint32) {
	r.mt[0] = s
	for i := 1; i < mtN; i++ {
		r.mt[i] = 1812433253*(r.mt[i-1]^(r.mt[i-1]>>30)) + uint32(i)
	}
	r.idx = mtN
}

func (r *PyRandom) genrandInt32() uint32 {
	if r.idx >= mtN {
		r.generate()
	}
	y := r.mt[r.idx]
	r.idx++
	y ^= y >> 11
	y ^= (y << 7) & 0x9d2c5680
	y ^= (y << 15) & 0xefc60000
	y ^= y >> 18
	return y
}

func (r *PyRandom) generate() {
	for kk := 0; kk < mtN-mtM; kk++ {
		y := (r.mt[kk] & mtUpperMask) | (r.mt[kk+1] & mtLowerMask)
		r.mt[kk] = r.mt[kk+mtM] ^ (y >> 1)
		if y&1 != 0 {
			r.mt[kk] ^= mtMatrixA
		}
	}
	for kk := mtN - mtM; kk < mtN-1; kk++ {
		y := (r.mt[kk] & mtUpperMask) | (r.mt[kk+1] & mtLowerMask)
		r.mt[kk] = r.mt[kk+mtM-mtN] ^ (y >> 1)
		if y&1 != 0 {
			r.mt[kk] ^= mtMatrixA
		}
	}
	y := (r.mt[mtN-1] & mtUpperMask) | (r.mt[0] & mtLowerMask)
	r.mt[mtN-1] = r.mt[mtM-1] ^ (y >> 1)
	if y&1 != 0 {
		r.mt[mtN-1] ^= mtMatrixA
	}
	r.idx = 0
}

// Random mirrors python random.random(): (a*67108864.0+b)/9007199254740992.0
func (r *PyRandom) Random() float64 {
	a := r.genrandInt32() >> 5
	b := r.genrandInt32() >> 6
	return (float64(a)*67108864.0 + float64(b)) / 9007199254740992.0
}

// Getrandbits mirrors python getrandbits(k).
func (r *PyRandom) Getrandbits(k int) uint32 {
	if k <= 0 {
		return 0
	}
	if k <= 32 {
		return r.genrandInt32() >> (32 - k)
	}
	// General case (unused by RecRun paths but implemented like CPython:
	// words filled least-significant first, top word shifted).
	words := (k + 31) / 32
	out := uint32(0)
	for i := 0; i < words; i++ {
		w := r.genrandInt32()
		remaining := k - i*32
		if remaining < 32 {
			w >>= (32 - remaining)
		}
		out |= w << (i * 32) // NOTE: only correct for k<=32 shifts; see Randbelow64
	}
	return out
}

// randbelow mirrors _randbelow_with_getrandbits.
func (r *PyRandom) randbelow(n int) int {
	if n <= 0 {
		return 0
	}
	k := bitLength(n)
	for {
		// getrandbits(k) for k<=32 (n here is len() which is small);
		// for larger use 32-bit chunks assembled into uint64.
		var v uint64
		if k <= 32 {
			v = uint64(r.genrandInt32() >> (32 - k))
		} else {
			// assemble k bits from least significant word
			remaining := k
			shift := uint(0)
			for remaining > 0 {
				take := remaining
				if take > 32 {
					take = 32
				}
				w := uint64(r.genrandInt32())
				if take < 32 {
					w >>= (32 - take)
				}
				v |= w << shift
				shift += uint(take)
				remaining -= take
			}
		}
		if v < uint64(n) {
			return int(v)
		}
	}
}

func bitLength(n int) int {
	k := 0
	for n > 0 {
		k++
		n >>= 1
	}
	return k
}

// Choice mirrors python Random.choice (seq[_randbelow(len)]).
func (r *PyRandom) ChoiceIndex(n int) int { return r.randbelow(n) }

// ShuffleObj shuffles a []any in place like python shuffle.
func (r *PyRandom) ShuffleObj(x []any) {
	for i := len(x) - 1; i >= 1; i-- {
		j := r.randbelow(i + 1)
		x[i], x[j] = x[j], x[i]
	}
}

// ShuffleStr shuffles candidate slices of Obj (challenge candidates).
func (r *PyRandom) ShuffleObjs(x []Obj) {
	for i := len(x) - 1; i >= 1; i-- {
		j := r.randbelow(i + 1)
		x[i], x[j] = x[j], x[i]
	}
}

// ShuffleIndices shuffles indices 0..n-1 and returns them.
func (r *PyRandom) ShuffleIndices(n int) []int {
	x := make([]int, n)
	for i := range x {
		x[i] = i
	}
	for i := n - 1; i >= 1; i-- {
		j := r.randbelow(i + 1)
		x[i], x[j] = x[j], x[i]
	}
	return x
}

// SampleIndices mirrors python Random.sample(range/population, k) index draws
// (pool method when n <= setsize, selected-set method otherwise).
func (r *PyRandom) SampleIndices(n, k int) []int {
	if k < 0 || k > n {
		panic("sample larger than population or negative")
	}
	result := make([]int, k)
	setsize := 21
	if k > 5 {
		// setsize += 4 ** ceil(log(k*3, 4))
		ceilLog := 0
		// smallest e with 4**e >= k*3
		v := 1
		for v < k*3 {
			v *= 4
			ceilLog++
		}
		pow := 1
		for i := 0; i < ceilLog; i++ {
			pow *= 4
		}
		setsize += pow
	}
	if n <= setsize {
		pool := make([]int, n)
		for i := range pool {
			pool[i] = i
		}
		for i := 0; i < k; i++ {
			j := r.randbelow(n - i)
			result[i] = pool[j]
			pool[j] = pool[n-i-1]
		}
	} else {
		selected := map[int]bool{}
		for i := 0; i < k; i++ {
			j := r.randbelow(n)
			for selected[j] {
				j = r.randbelow(n)
			}
			selected[j] = true
			result[i] = j
		}
	}
	return result
}
