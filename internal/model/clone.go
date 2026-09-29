package model

// Clone returns a deep copy of MatchMetadata.
func (m MatchMetadata) Clone() MatchMetadata {
	return m
}

// Clone returns a deep copy of StreamCandidate.
func (c StreamCandidate) Clone() StreamCandidate {
	return c
}

// Clone returns a deep copy of CameraCandidateSet.
func (s CameraCandidateSet) Clone() CameraCandidateSet {
	out := s
	if s.Available != nil {
		out.Available = make([]StreamCandidate, len(s.Available))
		copy(out.Available, s.Available)
	}
	return out
}

// Clone returns a deep copy of DesiredState.
func (d DesiredState) Clone() DesiredState {
	return d
}

// Clone returns a deep copy of SegmentReport.
func (r *SegmentReport) Clone() *SegmentReport {
	if r == nil {
		return nil
	}
	cpy := *r
	return &cpy
}

// Clone returns a deep copy of WorkerReport.
func (r WorkerReport) Clone() WorkerReport {
	out := r
	if r.Segment != nil {
		out.Segment = r.Segment.Clone()
	}
	return out
}

// Clone returns a deep copy of CameraStatus.
func (c CameraStatus) Clone() CameraStatus {
	return c
}

// Clone returns a deep copy of ServiceStatus.
func (s ServiceStatus) Clone() ServiceStatus {
	out := s
	if s.Cameras != nil {
		out.Cameras = make(map[CameraID]CameraStatus, len(s.Cameras))
		for k, v := range s.Cameras {
			out.Cameras[k] = v.Clone()
		}
	}
	out.Metadata = s.Metadata.Clone()
	return out
}
