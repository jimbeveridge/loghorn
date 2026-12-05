package web

import "net/http"

// storage answers GET /api/storage with the archive's usage
// (duckstore.Usage), or 404 for a store with no files.
func (s *server) storage(w http.ResponseWriter, r *http.Request) {
	u, ok := s.o.Store.ArchiveUsage()
	if !ok {
		writeError(w, http.StatusNotFound, "this store keeps no archive")
		return
	}
	writeJSON(w, http.StatusOK, u)
}
