package remote_test

import (
	"context"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/EarthBuild/earthbuild/engine/ir"
	"github.com/EarthBuild/earthbuild/engine/layer"
	"github.com/EarthBuild/earthbuild/engine/remote"
	"github.com/EarthBuild/earthbuild/engine/store"
)

// slow runs an action that takes until it is released.
type slow struct{ release chan struct{} }

func (s slow) RunAction(ctx context.Context, _ ir.NodeID) (layer.Result, error) {
	select {
	case <-s.release:
	case <-ctx.Done():
	}

	return layer.Result{Root: ir.DigestOf([]byte("made")), RootSize: 4}, nil
}

// A long action says it is still running, and keeps saying so.
//
// An Execute stream that carried nothing until the action finished was cut at
// two minutes by something between buck2 and this service: every action longer
// than that - a midnight-node crate, a build script that downloads - failed
// five times and then failed the build.
func TestALongActionReportsProgressUntilItIsDone(t *testing.T) {
	restore := ir.SelectHashForTest(t, ir.HashSHA256)
	defer restore()

	r := slow{release: make(chan struct{})}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	g := grpc.NewServer(grpc.ForceServerCodec(remote.Codec()))
	(&remote.Service{
		Cache:    &remote.Cache{Store: store.DirStore(t.TempDir())},
		Runner:   r,
		Progress: 10 * time.Millisecond,
	}).Register(g)

	go func() { _ = g.Serve(ln) }()
	t.Cleanup(g.Stop)

	conn, err := grpc.NewClient(ln.Addr().String(),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(grpc.ForceCodec(remote.Codec())))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = conn.Close() })

	stream, err := conn.NewStream(context.Background(),
		&grpc.StreamDesc{ServerStreams: true},
		"/build.bazel.remote.execution.v2.Execution/Execute")
	if err != nil {
		t.Fatal(err)
	}

	req := layer.EncodeExecuteForTest(ir.DigestOf([]byte("a slow action")), false)
	if err := stream.SendMsg(&req); err != nil {
		t.Fatal(err)
	}

	_ = stream.CloseSend()

	// Three updates while it runs, one per interval.
	for i := range 3 {
		var b []byte
		if err := stream.RecvMsg(&b); err != nil {
			t.Fatalf("update %d: %v", i, err)
		}

		op, err := layer.FinishedIn(b)
		if err != nil {
			t.Fatal(err)
		}

		if op.Done {
			t.Fatalf("update %d says done before the action finished", i)
		}
	}

	close(r.release)

	for {
		var b []byte
		if err := stream.RecvMsg(&b); err != nil {
			t.Fatalf("the stream ended before a finished operation: %v", err)
		}

		op, err := layer.FinishedIn(b)
		if err != nil {
			t.Fatal(err)
		}

		if op.Done {
			return
		}
	}
}
