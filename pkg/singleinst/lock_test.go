package singleinst_test

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/BeingNoAbility/mpvhub/pkg/singleinst"
)

func TestTryAcquireMutualExclusionNormalizationAndCrossThreadRelease(t *testing.T) {
	dir := t.TempDir()

	lock1, ok, err := singleinst.TryAcquire(dir)
	if err != nil || !ok || lock1 == nil {
		t.Fatalf("initial TryAcquire failed: lock=%v ok=%v err=%v", lock1, ok, err)
	}

	// Same path must collide.
	lock2, ok2, err2 := singleinst.TryAcquire(dir)
	if err2 != nil || ok2 || lock2 != nil {
		if lock2 != nil {
			lock2.Release()
		}
		t.Fatalf("second TryAcquire on same dir must fail to acquire: lock=%v ok=%v err=%v", lock2, ok2, err2)
	}

	// On Windows, different casing / uncleaned path / trailing separator must map to the SAME mutex.
	if runtime.GOOS == "windows" {
		variants := []string{
			strings.ToUpper(dir),
			strings.ToLower(dir) + `\`,
			filepath.Join(strings.ToUpper(dir), "."),
		}
		for _, v := range variants {
			lk, acquired, aerr := singleinst.TryAcquire(v)
			if aerr != nil || acquired || lk != nil {
				if lk != nil {
					lk.Release()
				}
				t.Fatalf("normalized Windows variant %q failed to collide with %q: ok=%v err=%v", v, dir, acquired, aerr)
			}
		}
	}

	// Release from a distinct OS-locked goroutine to verify cross-thread Release() works cleanly
	// (no Win32 ERROR_NOT_OWNER failure when bInitialOwner=0).
	released := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		lock1.Release()
		close(released)
	}()
	<-released

	// After cross-thread Release, a new TryAcquire must succeed immediately.
	lock3, ok3, err3 := singleinst.TryAcquire(dir)
	if err3 != nil || !ok3 || lock3 == nil {
		t.Fatalf("TryAcquire after cross-thread Release failed: lock=%v ok=%v err=%v", lock3, ok3, err3)
	}
	lock3.Release()
}
