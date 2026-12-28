package client

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func FuzzMergeResponse(f *testing.F) {
	f.Attr("capability", "forge/auto-merge-create")
	const later = "Please try again later"
	const scheduled = "pull request is already scheduled to auto merge when checks succeed [pull_id: "
	f.Add([]byte(`{"message":"` + later + `"}`))
	f.Add([]byte(`{"message":"Please try again later!"}`))
	f.Add([]byte(`{"message":"` + scheduled + `1]"}`))
	f.Add([]byte(`{"message":"Merge conflicts"}`))
	f.Add([]byte(`{"message":`))
	f.Fuzz(func(t *testing.T, body []byte) {
		request := httptest.NewRequest(http.MethodPost, "/repos/o/r/pulls/1/merge", nil)
		var reply struct{ Message string }
		valid := json.Unmarshal(body, &reply) == nil
		for _, status := range []int{http.StatusMethodNotAllowed, http.StatusConflict, http.StatusForbidden} {
			resp := &http.Response{Request: request, StatusCode: status, Body: io.NopCloser(bytes.NewReader(body))}
			retry, err := retryMerge(t.Context(), resp, nil)
			require.Equal(t, valid && status == http.StatusMethodNotAllowed && reply.Message == later, retry)
			if valid && status == http.StatusConflict && strings.HasPrefix(reply.Message, scheduled) {
				require.ErrorIs(t, err, ErrAutoMergeAlreadyScheduled)
			} else {
				require.NoError(t, err)
			}
			// The SDK still has to read the response after the retry decision.
			got, readErr := io.ReadAll(resp.Body)
			require.NoError(t, readErr)
			if !bytes.Equal(body, got) {
				t.Fatalf("HTTP %d: retryMerge changed the response body", status)
			}
		}
	})
}
