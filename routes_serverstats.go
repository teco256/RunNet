package main

import (
	"encoding/json"
	"strings"
	"time"
)

// ssLive replicates match.py _live for a match_presence record.
func ssLive(record Obj) bool {
	if record == nil {
		return false
	}
	expires, present := record["ExpiresAt"]
	if !present {
		expires = record["expiresAt"]
	}
	if expires == nil {
		return true
	}
	nowFloat := float64(time.Now().UnixNano()) / 1e9
	switch t := expires.(type) {
	case bool:
		// python bool is an int subclass: float(True)=1, float(False)=0.
		if t {
			return 1.0 > nowFloat
		}
		return 0.0 > nowFloat
	case int:
		return float64(t) > nowFloat
	case int64:
		return float64(t) > nowFloat
	case float64:
		return t > nowFloat
	case json.Number:
		f, err := t.Float64()
		if err != nil {
			// Falls through to the datetime attempt in python (str form),
			// which fails to parse and yields True; a numeric literal
			// that does not parse as float is not expected here.
			return true
		}
		return f > nowFloat
	case string:
		parsed, ok := ParseISO(strings.ReplaceAll(t, "Z", "+00:00"))
		if !ok {
			return true
		}
		return parsed.After(NowUTC())
	default:
		return true
	}
}

func ssGetServerstats(c *Ctx) {
	onlinePlayers := 0
	for _, item := range IterRecordItems("match_presence") {
		if ssLive(item.Record) {
			onlinePlayers++
		}
	}
	totalAccounts := len(IterRecords("accounts"))
	c.OK(Obj{"OnlinePlayers": onlinePlayers, "TotalAccounts": totalAccounts})
}

func registerServerstats(r *Router) {
	r.Get("/serverstats", ssGetServerstats)
}
