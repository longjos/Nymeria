package tailgate

// Test hooks for the external tailgate_test package.

// ReadFrames exposes the SSE frame reader for vector tests.
var ReadFrames = readFrames

// PreviewCount is how many pending pairings the service holds.
func (s *Service) PreviewCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.previews)
}
