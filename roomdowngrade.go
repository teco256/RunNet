package main

// Mirrors room_downgrade.py.

const down_wt_varint = 0
const down_wt_fixed64 = 1
const down_wt_len = 2
const down_wt_fixed32 = 5

const down_target_version = 123
const down_circuit_field = 28
const down_fn100_sentinel uint64 = 0xFFFFFFFFFFFFFFFF

func down_stats(input_bytes int) Obj {
	return Obj{
		"schemaVersion":        0,
		"originalVersion":      0,
		"versionPatched":       false,
		"objectBlobs":          0,
		"objectsModified":      0,
		"fn100Removed":         0,
		"fn5Removed":           0,
		"circuitFieldsRemoved": 0,
		"circuitBytesRemoved":  0,
		"inputBytes":           input_bytes,
		"outputBytes":          0,
	}
}

func down_inc_stat(stats Obj, key string, delta int) {
	stats[key] = AsInt(stats[key], 0) + delta
}

// down_read_varint mirrors python read_varint, capped at 64 bits: bytes
// beyond a 64-bit shift are still consumed (so positions/truncation agree)
// but their bits are discarded, like a normal Go varint decoder.
func down_read_varint(data []byte, pos int) (uint64, int, bool) {
	var result uint64
	var shift uint
	for pos < len(data) {
		b := data[pos]
		pos++
		if shift < 64 {
			result |= uint64(b&0x7F) << shift
		}
		if b&0x80 == 0 {
			return result, pos, true
		}
		shift += 7
	}
	return 0, pos, false
}

func down_read_tag(data []byte, pos int) (uint64, int, int, bool) {
	if pos >= len(data) {
		return 0, 0, pos, false
	}
	wire_type := int(data[pos] & 7)
	tag, following, ok := down_read_varint(data, pos)
	if !ok {
		return 0, wire_type, following, false
	}
	return tag / 8, wire_type, following, true
}

func down_encode_varint(value uint64) []byte {
	out := []byte{}
	for {
		b := byte(value % 128)
		value /= 128
		if value != 0 {
			out = append(out, b|0x80)
		} else {
			out = append(out, b)
			return out
		}
	}
}

func down_concat(parts [][]byte) []byte {
	total := 0
	for _, p := range parts {
		total += len(p)
	}
	out := make([]byte, 0, total)
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func down_with_payload(tag []byte, payload []byte) [][]byte {
	return [][]byte{tag, down_encode_varint(uint64(len(payload))), payload}
}

// down_slice mirrors python slicing, which silently truncates hi (and
// yields empty when lo is past the end) instead of raising.
func down_slice(data []byte, lo int, hi int) []byte {
	if lo < 0 {
		lo = 0
	}
	if lo >= len(data) {
		return []byte{}
	}
	if hi > len(data) {
		hi = len(data)
	}
	if hi < lo {
		hi = lo
	}
	return data[lo:hi]
}

// down_end_pos returns payload_pos+length, saturating to total+1 when the
// claimed length exceeds the whole buffer. Callers that check truncation
// compare the raw length first; callers that do not (python fn14 / fn30 /
// fn5 paths) only observe that the position lands past the end.
func down_end_pos(payload_pos int, length uint64, total int) int {
	if length > uint64(total) {
		return total + 1
	}
	return payload_pos + int(length)
}

func down_skip_field(data []byte, pos int, wire_type int) (int, bool) {
	if wire_type == down_wt_varint {
		_, end, ok := down_read_varint(data, pos)
		return end, ok
	}
	var end int
	if wire_type == down_wt_fixed64 {
		end = pos + 8
	} else if wire_type == down_wt_len {
		length, payload_pos, ok := down_read_varint(data, pos)
		if !ok {
			return 0, false
		}
		// payload_pos <= len(data) here (varint ok), so this is exact.
		if length > uint64(len(data)-payload_pos) {
			return 0, false
		}
		return payload_pos + int(length), true
	} else if wire_type == down_wt_fixed32 {
		end = pos + 4
	} else {
		return 0, false
	}
	if end > len(data) {
		return 0, false
	}
	return end, true
}

func down_strip_circuit_fields(blob []byte, stats Obj) []byte {
	out := [][]byte{}
	pos := 0
	for pos < len(blob) {
		field_start := pos
		field_number, wire_type, value_pos, ok := down_read_tag(blob, pos)
		if !ok {
			out = append(out, blob[field_start:])
			break
		}
		if field_number == down_circuit_field {
			field_end, ok := down_skip_field(blob, value_pos, wire_type)
			if !ok {
				out = append(out, blob[field_start:])
				break
			}
			down_inc_stat(stats, "circuitFieldsRemoved", 1)
			down_inc_stat(stats, "circuitBytesRemoved", field_end-field_start)
			pos = field_end
			continue
		}
		if wire_type == down_wt_len {
			length, payload_pos, ok := down_read_varint(blob, value_pos)
			if !ok || length > uint64(len(blob)-payload_pos) {
				out = append(out, blob[field_start:])
				break
			}
			payload_end := payload_pos + int(length)
			payload, removed := down_strip_circuit_fields_safe(blob[payload_pos:payload_end], stats)
			if removed {
				out = append(out, down_with_payload(blob[field_start:value_pos], payload)...)
			} else {
				out = append(out, blob[field_start:payload_end])
			}
			pos = payload_end
			continue
		}
		field_end, ok := down_skip_field(blob, value_pos, wire_type)
		if !ok {
			out = append(out, blob[field_start:])
			break
		}
		out = append(out, blob[field_start:field_end])
		pos = field_end
	}
	return down_concat(out)
}

func down_strip_circuit_fields_safe(blob []byte, stats Obj) ([]byte, bool) {
	before := AsInt(stats["circuitFieldsRemoved"], 0)
	pos := 0
	for pos < len(blob) {
		_, wire_type, value_pos, ok := down_read_tag(blob, pos)
		if !ok {
			return blob, false
		}
		end, ok := down_skip_field(blob, value_pos, wire_type)
		if !ok {
			return blob, false
		}
		pos = end
	}
	stripped := down_strip_circuit_fields(blob, stats)
	return stripped, AsInt(stats["circuitFieldsRemoved"], 0) > before
}

func down_strip_fn5_from_fn14(blob []byte) []byte {
	out := [][]byte{}
	pos := 0
	for pos < len(blob) {
		field_start := pos
		field_number, wire_type, value_pos, ok := down_read_tag(blob, pos)
		if !ok {
			out = append(out, blob[field_start:])
			break
		}
		var field_end int
		if wire_type == down_wt_varint {
			_, end, ok := down_read_varint(blob, value_pos)
			if !ok {
				out = append(out, blob[field_start:])
				break
			}
			field_end = end
		} else if wire_type == down_wt_len {
			length, payload_pos, ok := down_read_varint(blob, value_pos)
			if !ok {
				out = append(out, blob[field_start:])
				break
			}
			field_end = down_end_pos(payload_pos, length, len(blob))
		} else if wire_type == down_wt_fixed32 {
			field_end = value_pos + 4
		} else if wire_type == down_wt_fixed64 {
			field_end = value_pos + 8
		} else {
			out = append(out, blob[field_start:])
			break
		}
		if field_number != 5 {
			out = append(out, down_slice(blob, field_start, field_end))
		}
		pos = field_end
	}
	return down_concat(out)
}

func down_process_object_blob(blob []byte, stats Obj) []byte {
	out := [][]byte{}
	pos := 0
	changed := false
	for pos < len(blob) {
		field_start := pos
		field_number, wire_type, value_pos, ok := down_read_tag(blob, pos)
		if !ok {
			out = append(out, blob[field_start:])
			break
		}

		if field_number == down_circuit_field {
			field_end, ok := down_skip_field(blob, value_pos, wire_type)
			if !ok {
				out = append(out, blob[field_start:])
				break
			}
			down_inc_stat(stats, "circuitFieldsRemoved", 1)
			down_inc_stat(stats, "circuitBytesRemoved", field_end-field_start)
			changed = true
			pos = field_end
			continue
		}

		if field_number == 100 && wire_type == down_wt_varint {
			value, field_end, ok := down_read_varint(blob, value_pos)
			if !ok {
				out = append(out, blob[field_start:])
				break
			}
			if value == down_fn100_sentinel {
				down_inc_stat(stats, "fn100Removed", 1)
				changed = true
			} else {
				out = append(out, blob[field_start:field_end])
			}
			pos = field_end
			continue
		}

		if field_number == 14 && wire_type == down_wt_len {
			length, payload_pos, ok := down_read_varint(blob, value_pos)
			if !ok {
				out = append(out, blob[field_start:])
				break
			}
			// Python has no truncation check here: the payload slice is
			// silently truncated and pos jumps past the end.
			field_end := down_end_pos(payload_pos, length, len(blob))
			stripped := down_strip_fn5_from_fn14(down_slice(blob, payload_pos, field_end))
			if uint64(len(stripped)) != length {
				down_inc_stat(stats, "fn5Removed", 1)
				changed = true
			}
			out = append(out, down_with_payload(blob[field_start:value_pos], stripped)...)
			pos = field_end
			continue
		}

		if wire_type == down_wt_len {
			length, payload_pos, ok := down_read_varint(blob, value_pos)
			if !ok || length > uint64(len(blob)-payload_pos) {
				out = append(out, blob[field_start:])
				break
			}
			payload_end := payload_pos + int(length)
			payload, removed := down_strip_circuit_fields_safe(blob[payload_pos:payload_end], stats)
			if removed {
				out = append(out, down_with_payload(blob[field_start:value_pos], payload)...)
				changed = true
			} else {
				out = append(out, blob[field_start:payload_end])
			}
			pos = payload_end
			continue
		}

		var field_end int
		if wire_type == down_wt_varint {
			_, end, ok := down_read_varint(blob, value_pos)
			if !ok {
				out = append(out, blob[field_start:])
				break
			}
			field_end = end
		} else if wire_type == down_wt_fixed32 {
			field_end = value_pos + 4
		} else if wire_type == down_wt_fixed64 {
			field_end = value_pos + 8
		} else {
			out = append(out, blob[field_start:])
			break
		}
		out = append(out, down_slice(blob, field_start, field_end))
		pos = field_end
	}
	if changed {
		down_inc_stat(stats, "objectsModified", 1)
	}
	return down_concat(out)
}

func down_patch_fn30(data []byte, stats Obj) []byte {
	pos := 0
	for pos < len(data) {
		field_number, wire_type, value_pos, ok := down_read_tag(data, pos)
		if !ok {
			break
		}
		if field_number == 30 && wire_type == down_wt_varint {
			value, field_end, ok := down_read_varint(data, value_pos)
			if !ok {
				break
			}
			stats["originalVersion"] = int(value)
			if value <= down_target_version {
				return data
			}
			stats["versionPatched"] = true
			return down_concat([][]byte{
				data[:pos],
				down_encode_varint(30*8 + down_wt_varint),
				down_encode_varint(down_target_version),
				data[field_end:],
			})
		}
		if wire_type == down_wt_varint {
			_, end, ok := down_read_varint(data, value_pos)
			if !ok {
				break
			}
			pos = end
		} else if wire_type == down_wt_len {
			length, payload_pos, ok := down_read_varint(data, value_pos)
			if !ok {
				break
			}
			pos = down_end_pos(payload_pos, length, len(data))
		} else if wire_type == down_wt_fixed32 {
			pos = value_pos + 4
		} else if wire_type == down_wt_fixed64 {
			pos = value_pos + 8
		} else {
			break
		}
	}
	return data
}

func DowngradeScene(data []byte) ([]byte, Obj) {
	stats := down_stats(len(data))
	out := [][]byte{}
	pos := 0
	for pos < len(data) {
		field_start := pos
		field_number, wire_type, value_pos, ok := down_read_tag(data, pos)
		if !ok {
			out = append(out, data[field_start:])
			break
		}

		if field_number == down_circuit_field {
			field_end, ok := down_skip_field(data, value_pos, wire_type)
			if !ok {
				out = append(out, data[field_start:])
				break
			}
			down_inc_stat(stats, "circuitFieldsRemoved", 1)
			down_inc_stat(stats, "circuitBytesRemoved", field_end-field_start)
			pos = field_end
			continue
		}

		if wire_type == down_wt_varint {
			value, field_end, ok := down_read_varint(data, value_pos)
			if !ok {
				out = append(out, data[field_start:])
				break
			}
			if field_number == 1 {
				stats["schemaVersion"] = int(value)
			}
			out = append(out, data[field_start:field_end])
			pos = field_end
		} else if wire_type == down_wt_len {
			length, payload_pos, ok := down_read_varint(data, value_pos)
			if !ok || length > uint64(len(data)-payload_pos) {
				out = append(out, data[field_start:])
				break
			}
			payload_end := payload_pos + int(length)
			blob := data[payload_pos:payload_end]
			tag := data[field_start:value_pos]
			if field_number == 2 {
				down_inc_stat(stats, "objectBlobs", 1)
				out = append(out, down_with_payload(tag, down_process_object_blob(blob, stats))...)
			} else {
				payload, removed := down_strip_circuit_fields_safe(blob, stats)
				if removed {
					out = append(out, down_with_payload(tag, payload)...)
				} else {
					out = append(out, data[field_start:payload_end])
				}
			}
			pos = payload_end
		} else if wire_type == down_wt_fixed32 {
			field_end := value_pos + 4
			out = append(out, down_slice(data, field_start, field_end))
			pos = field_end
		} else if wire_type == down_wt_fixed64 {
			field_end := value_pos + 8
			out = append(out, down_slice(data, field_start, field_end))
			pos = field_end
		} else {
			out = append(out, data[field_start:])
			break
		}
	}

	result := down_patch_fn30(down_concat(out), stats)
	stats["outputBytes"] = len(result)
	return result, stats
}
