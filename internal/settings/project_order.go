package settings

import "slices"

// ProjectOrder is shared by all clients of this installation. Projects absent
// from IDs follow the saved rows in creation order.
type ProjectOrder struct {
	IDs      []string `json:"ids"`
	Revision int64    `json:"revision"`
}

func projectOrder(config Object) ProjectOrder {
	value := object(config["projectOrder"])
	revision, _ := number(value["revision"])
	order := ProjectOrder{Revision: int64(revision)}
	for _, id := range list(value["ids"]) {
		if name := text(id); name != "" {
			order.IDs = append(order.IDs, name)
		}
	}
	return order
}

func (store *Store) ProjectOrder() ProjectOrder {
	return projectOrder(store.snapshot())
}

// Check for a prior import under the same lock as the write. Two browsers can
// both have read the initial empty order before either starts its migration.
func (store *Store) SaveProjectOrder(ids []string, onlyIfUnset bool) (ProjectOrder, error) {
	var order ProjectOrder
	err := store.update(func(config Object) error {
		order = projectOrder(config)
		if (onlyIfUnset && order.Revision != 0) || slices.Equal(order.IDs, ids) {
			return errNoChange
		}
		order = ProjectOrder{IDs: slices.Clone(ids), Revision: order.Revision + 1}
		config["projectOrder"] = order
		return nil
	})
	return order, err
}
