package app

import (
	"context"
	"errors"

	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

var errReadOnly = errors.New("uhoh is read-only now, so nothing was changed")

// readOnly is a cluster that can't be changed. The actions are not offered either.
// This is the second lock, for when we forget one.
type readOnly struct{ Source }

func (readOnly) Preview(context.Context, kubernetes.Change) (kubernetes.Preview, error) {
	return kubernetes.Preview{}, errReadOnly
}

func (readOnly) Apply(context.Context, kubernetes.Change, kubernetes.Preview) error {
	return errReadOnly
}
