package nt4input

import (
	"math"
	"strings"

	"github.com/FRC-2064/Bromeliad/internal/model"
)

// FMSParser decodes topics below /FMSInfo/ according to wpilib-2026-fmsinfo profile.
type FMSParser struct {
	numericCompatibility bool
	meta                 model.MatchMetadata
}

func NewFMSParser(numericCompat bool) *FMSParser {
	return &FMSParser{numericCompatibility: numericCompat}
}

// CurrentMetadata returns a snapshot copy of parsed match metadata.
func (p *FMSParser) CurrentMetadata() model.MatchMetadata {
	return p.meta.Clone()
}

// ParseTopicUpdate updates internal metadata based on topic name and value.
func (p *FMSParser) ParseTopicUpdate(name string, val any, epoch uint64, serverTimestamp int64) bool {
	if !strings.HasPrefix(name, "/FMSInfo/") {
		return false
	}
	field := strings.TrimPrefix(name, "/FMSInfo/")
	p.meta.Epoch = epoch
	p.meta.ServerTimestamp = serverTimestamp

	switch field {
	case "FMSControlData":
		intVal, ok := p.toInt64(val)
		if ok && intVal >= 0 && intVal <= math.MaxUint32 {
			p.meta.RawControlData = uint32(intVal)
			p.meta.ControlValid = true
			return true
		}
		p.meta.ControlValid = false
	case "EventName":
		if s, ok := val.(string); ok {
			p.meta.EventName = s
			return true
		}
	case "MatchNumber":
		if n, ok := p.toInt64(val); ok && n >= 0 && n <= 65535 {
			p.meta.MatchNumber = int(n)
			return true
		}
	case "ReplayNumber":
		if n, ok := p.toInt64(val); ok && n >= 0 && n <= 255 {
			p.meta.ReplayNumber = int(n)
			return true
		}
	case "MatchType":
		if n, ok := p.toInt64(val); ok {
			p.meta.MatchType = model.MatchType(n)
			return true
		}
	case "StationNumber":
		if n, ok := p.toInt64(val); ok && n >= 1 && n <= 3 {
			p.meta.StationNumber = int(n)
			return true
		}
	case "IsRedAlliance":
		if b, ok := val.(bool); ok {
			p.meta.IsRedAlliance = b
			p.meta.AllianceValid = true
			return true
		}
	}
	return false
}

func (p *FMSParser) toInt64(val any) (int64, bool) {
	switch v := val.(type) {
	case int:
		return int64(v), true
	case int32:
		return int64(v), true
	case int64:
		return v, true
	case uint:
		return int64(v), true
	case uint32:
		return int64(v), true
	case uint64:
		if v <= math.MaxInt64 {
			return int64(v), true
		}
		return 0, false
	case float64:
		if !p.numericCompatibility {
			return 0, false
		}
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return 0, false
		}
		if v != math.Trunc(v) {
			return 0, false
		}
		if v < float64(math.MinInt64) || v > float64(math.MaxInt64) {
			return 0, false
		}
		return int64(v), true
	default:
		return 0, false
	}
}
