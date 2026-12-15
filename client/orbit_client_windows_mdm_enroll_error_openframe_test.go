package client

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOrbitClientOpenframeReportWindowsMDMEnrollError(t *testing.T) {
	var gotMethod, gotPath string
	var gotBody map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath = r.Method, r.URL.Path
		require.NoError(t, json.NewDecoder(r.Body).Decode(&gotBody))
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	_, nodeKeyPath := newNodeKeyFile(t, "a-node-key")
	oc := newReenrollTestClient(t, srv.URL, nodeKeyPath)

	require.NoError(t, oc.OpenframeReportWindowsMDMEnrollError("0x80180014"))
	require.Equal(t, http.MethodPost, gotMethod)
	require.Equal(t, "/api/fleet/orbit/windows_mdm_enroll_error", gotPath)
	require.Equal(t, map[string]string{"orbit_node_key": "a-node-key", "enroll_error": "0x80180014"}, gotBody)
}
