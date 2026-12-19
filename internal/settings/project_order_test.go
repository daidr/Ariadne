package settings

import (
	"slices"
	"sync"
	"testing"
)

func TestProjectOrderSurvivesRestartAndConcurrentImports(t *testing.T) {
	store := newStore(t)
	var group sync.WaitGroup
	for _, ids := range [][]string{{"a", "b"}, {"b", "a"}} {
		group.Go(func() {
			if order, err := store.SaveProjectOrder(ids, true); err != nil || order.Revision != 1 {
				t.Errorf("import = %+v, %v", order, err)
			}
		})
	}
	group.Wait()
	first := store.ProjectOrder()
	reopened, err := Open(store.path)
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.ProjectOrder(); got.Revision != 1 || len(got.IDs) != 2 || !slices.Equal(got.IDs, first.IDs) {
		t.Fatalf("reopened order = %+v, before restart = %+v", got, first)
	}
	if err := reopened.ForgetProject("b"); err != nil {
		t.Fatal(err)
	}
	if got := reopened.ProjectOrder(); got.Revision != 2 || !slices.Equal(got.IDs, []string{"a"}) {
		t.Fatalf("after deleting b = %+v", got)
	}
}
