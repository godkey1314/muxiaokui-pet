package pack

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/store"
)

func TestLoaderActivePackIDConcurrentAccessNoDeadlock(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	loader := NewLoader(filepath.Join(root, "packs"), st)
	validIDs := map[string]struct{}{
		"local-alpha": {},
		"local-beta":  {},
	}
	for id := range validIDs {
		if _, err := loader.CreatePack(ctx, protocol.CreatePackRequest{ID: id, Name: id}); err != nil {
			t.Fatalf("seed CreatePack(%s): %v", id, err)
		}
	}

	const extraPacks = 4
	for i := 0; i < extraPacks; i++ {
		validIDs[fmt.Sprintf("local-extra-%d", i)] = struct{}{}
	}

	errCh := make(chan error, 64)
	reportErr := func(err error) {
		select {
		case errCh <- err:
		default:
		}
	}

	done := make(chan struct{})
	var wg sync.WaitGroup

	// Concurrent readers calling public ActivePackID.
	for r := 0; r < 6; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				got := loader.ActivePackID(ctx)
				if got == "" {
					continue
				}
				if _, ok := validIDs[got]; !ok {
					reportErr(fmt.Errorf("ActivePackID returned unexpected id %q", got))
					return
				}
			}
		}()
	}

	// Concurrent readers calling ListPacks (holds RLock and calls activePackIDLocked).
	for r := 0; r < 3; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				resp, listErr := loader.ListPacks(ctx)
				if listErr != nil {
					reportErr(fmt.Errorf("ListPacks failed: %w", listErr))
					return
				}
				if resp.ActivePackID != "" {
					if _, ok := validIDs[resp.ActivePackID]; !ok {
						reportErr(fmt.Errorf("ListPacks returned unexpected ActivePackID %q", resp.ActivePackID))
						return
					}
				}
			}
		}()
	}

	// Concurrent writers calling SetActivePack, UpdatePack, and CreatePack (all hold Lock).
	wg.Add(1)
	go func() {
		defer wg.Done()
		targets := []string{"local-alpha", "local-beta"}
		for i := 0; i < 20; i++ {
			id := targets[i%len(targets)]
			if _, setErr := loader.SetActivePack(ctx, id); setErr != nil {
				reportErr(fmt.Errorf("SetActivePack(%s) failed: %w", id, setErr))
				return
			}
		}
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 10; i++ {
			_, updErr := loader.UpdatePack(ctx, "local-alpha", protocol.UpdatePackRequest{
				Name: fmt.Sprintf("Alpha-%d", i),
			})
			if updErr != nil {
				reportErr(fmt.Errorf("UpdatePack(local-alpha) failed: %w", updErr))
				return
			}
		}
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < extraPacks; i++ {
			id := fmt.Sprintf("local-extra-%d", i)
			if _, crErr := loader.CreatePack(ctx, protocol.CreatePackRequest{ID: id, Name: id}); crErr != nil {
				reportErr(fmt.Errorf("CreatePack(%s) failed: %w", id, crErr))
				return
			}
		}
	}()

	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for concurrent pack loader operations (possible deadlock)")
	}

	close(errCh)
	for err := range errCh {
		t.Error(err)
	}

	finalID := loader.ActivePackID(ctx)
	if finalID == "" {
		t.Fatalf("expected non-empty ActivePackID after concurrent operations")
	}
	if _, ok := validIDs[finalID]; !ok {
		t.Fatalf("unexpected final ActivePackID %q", finalID)
	}
}
