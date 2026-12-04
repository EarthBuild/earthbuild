package subcmd

import (
	"testing"
	"time"

	controlapi "github.com/moby/buildkit/api/services/control"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestSessionHistoryJSON(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 12, 2, 15, 4, 5, 0, time.UTC)
	byt, err := sessionHistoryJSON([]*controlapi.SessionHistoryResponse_History{
		{SessionID: "s1", Start: timestamppb.New(start)},
	})
	require.NoError(t, err)
	// Times stay RFC 3339 strings (as under gogo's *time.Time), not {"seconds":...}.
	assert.JSONEq(t, `[{"sessionID":"s1","start":"2026-12-02T15:04:05Z"}]`, string(byt))
}
