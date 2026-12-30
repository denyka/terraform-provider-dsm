package client

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// ErrNotFound is returned only where DSM answered and the object was absent.
var ErrNotFound = errors.New("DSM has no such object")

func ignoreNotFound(err error) error {
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

// item is one object of a DSM list. One in an unexpected form keeps what could be read of it: it may be anyone's,
// and must not stand in the way of the others.
type item interface {
	key() (id, description string)
	unreadable() error
}

// byID returns ErrNotFound only where every item's id is known.
func byID[T item](all []T, id string) (T, error) {
	var none T
	err := ErrNotFound
	for _, o := range all {
		switch got, _ := o.key(); got {
		case id:
			return o, o.unreadable()
		case "":
			err = o.unreadable()
		}
	}
	return none, err
}

// find returns the item with an id or, where there is none, the only one with a description.
func find[T item](all []T, key string) (T, error) {
	var found []T
	var ids []string
	for _, o := range all {
		id, description := o.key()
		if id == key {
			return o, o.unreadable()
		}
		if description == key {
			found, ids = append(found, o), append(ids, id)
		}
	}
	switch len(found) {
	case 0:
		return byID(all, key)
	case 1:
		return found[0], found[0].unreadable()
	}
	return found[0], fmt.Errorf("%d objects have this description: use one of the ids %s", len(found), strings.Join(ids, ", "))
}

// added returns what a create made: the new item that is the wanted one or, where DSM accepted the create and stored
// it in another form, the only new item.
func added[T item](before, after []T, wanted func(T) bool, sent error) (T, bool) {
	fresh := slices.DeleteFunc(slices.Clone(after), func(o T) bool {
		id, _ := o.key()
		return id == "" || slices.ContainsFunc(before, func(b T) bool { old, _ := b.key(); return old == id })
	})
	if i := slices.IndexFunc(fresh, wanted); i >= 0 {
		return fresh[i], true
	}
	if sent == nil && len(fresh) == 1 {
		return fresh[0], true
	}
	var none T
	return none, false
}

// answerLost is true for a write that DSM may have carried out although it failed here: only DSM's own refusal is
// a definite no.
func answerLost(err error) bool {
	var notSent *notSentError
	var refused *APIError
	return err != nil && !errors.As(err, &notSent) && !errors.As(err, &refused)
}

// change sends a write that restarts DSM's web server and, unless DSM refused it, lets settle read what DSM holds now.
// DSM answers first and restarts then, and a write that is cut off may not be sent again: so the restart gets its
// time while the turn is held. A run that is cancelled still reads the outcome, or a new object would be on the NAS
// and not in the state. settle receives the write's own error, which its verdict replaces.
func (c *Client) change(ctx context.Context, req Request, settle func(ctx context.Context, sent error) error) error {
	req.Version, req.Post, req.Write, req.Restarts = 1, true, webServer, true
	deadline, _ := ctx.Deadline() // Exclusive sets one
	reserve := min(c.cfg.RestartPause+c.restartWindow, time.Until(deadline)/2)
	sending, stop := context.WithDeadline(ctx, deadline.Add(-reserve))
	defer stop()
	sent := c.Call(sending, req, nil)
	if sent != nil && !answerLost(sent) {
		return sent
	}
	ctx, cancel := context.WithDeadline(context.WithoutCancel(ctx), deadline)
	defer cancel()
	select {
	case <-time.After(c.cfg.RestartPause):
	case <-ctx.Done():
	}
	if err := settle(ctx, sent); err != nil {
		return errors.Join(sent, err)
	}
	return nil
}

// stored turns what DSM holds otherwise than wanted into an error: it answers success to writes it ignores.
func stored(differences []string) error {
	if len(differences) == 0 {
		return nil
	}
	return errors.New("DSM did not store all of the change: " + strings.Join(differences, "; "))
}
