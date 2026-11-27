package unifi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
)

// This file holds the request and response handling the generated resource
// clients share. Two response contracts cover every resource the controller
// exposes: the v1 REST endpoints wrap everything in {"meta":…,"data":[…]},
// answering a single object as a one-element array, while the v2 endpoints
// answer the value itself.

// envelope is the v1 response body. Meta carries the controller's own status,
// which the readers below ignore: a request that failed has already been
// turned into an error by do.
type envelope[T any] struct {
	Meta meta `json:"meta"`
	Data []T  `json:"data"`
}

// onlyElement returns the sole element of a collection, and NotFoundError when
// the collection does not hold exactly one. Reading one v1 object means asking
// for a collection and insisting it came back with one thing in it.
func onlyElement[T any](items []T) (*T, error) {
	if len(items) != 1 {
		return nil, &NotFoundError{}
	}
	return &items[0], nil
}

// envelopeList reads a v1 collection.
func envelopeList[T any](
	ctx context.Context,
	c *ApiClient,
	path string,
	query ...map[string]string,
) ([]T, error) {
	var resp envelope[T]
	if err := c.do(ctx, http.MethodGet, path, nil, &resp, query...); err != nil {
		return nil, err
	}
	return resp.Data, nil
}

// envelopeOne issues a v1 request that answers with exactly one object: a read
// by id, or a create.
func envelopeOne[T any](ctx context.Context, c *ApiClient, method, path string, body any) (*T, error) {
	var resp envelope[T]
	if err := c.do(ctx, method, path, body, &resp); err != nil {
		return nil, err
	}
	return onlyElement(resp.Data)
}

// ErrCreateNotStored reports a create the controller acknowledged without
// storing. Network 11.0.104 does this for collections it no longer serves,
// among them dpiapp, dpigroup and the classic firewall rules: the POST
// answers rc ok and echoes the body, carrying no _id, and the collection
// stays empty.
var ErrCreateNotStored = errors.New("controller acknowledged the create but stored nothing")

// envelopeCreate issues a v1 create and insists on the id the controller
// assigned. A reply without one is not an object a caller can address
// again, so it is an error, not a success with an empty ID.
func envelopeCreate[T any](ctx context.Context, c *ApiClient, method, path string, body any, idOf func(*T) string) (*T, error) {
	created, err := envelopeOne[T](ctx, c, method, path, body)
	if err != nil {
		return nil, err
	}
	if idOf(created) == "" {
		return nil, fmt.Errorf("%w: %s %s answered with no _id", ErrCreateNotStored, method, path)
	}
	return created, nil
}

// envelopeUpdate issues a v1 PUT.
//
// A successful write does not always answer with the object it wrote: the UDM
// SE returns an empty data array. So an empty answer is re-read through reread
// rather than reported as NotFound.
func envelopeUpdate[T any](
	ctx context.Context,
	c *ApiClient,
	path string,
	body any,
	reread func() (*T, error),
) (*T, error) {
	var resp envelope[T]
	if err := c.do(ctx, http.MethodPut, path, body, &resp); err != nil {
		return nil, err
	}
	if len(resp.Data) == 0 {
		return reread()
	}
	return onlyElement(resp.Data)
}

// envelopeMasked writes only the named wire fields to a v1 endpoint. Resolving
// the mask is a failure of its own -- an unknown field name is an error, not a
// silent omission -- so it happens before anything reaches the wire. See
// maskedBody.
func envelopeMasked[T any](
	ctx context.Context,
	c *ApiClient,
	path string,
	d *T,
	fields []string,
	reread func() (*T, error),
) (*T, error) {
	body, err := maskedBody(d, fields)
	if err != nil {
		return nil, err
	}
	return envelopeUpdate(ctx, c, path, body, reread)
}

// bareList reads a v2 collection, whose body is the array itself.
func bareList[T any](
	ctx context.Context,
	c *ApiClient,
	path string,
	query ...map[string]string,
) ([]T, error) {
	var resp []T
	if err := c.do(ctx, http.MethodGet, path, nil, &resp, query...); err != nil {
		return nil, err
	}
	return resp, nil
}

// bareOne issues a v2 request whose body is the object itself.
func bareOne[T any](ctx context.Context, c *ApiClient, method, path string, body any) (*T, error) {
	var resp T
	if err := c.do(ctx, method, path, body, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// bareMasked writes only the named wire fields to a v2 endpoint. See
// envelopeMasked for why the mask resolves first.
//
// A v2 PUT replaces the stored object with the body; it does not merge.
// Measured on 10.6.101 against firewall-policies and static-dns: a body of
// _id plus one field is refused with HTTP 400 naming every required field it
// lacks, and the stored object sent back minus one key clears that key
// (TestIntegrationV2PartialWriteReplaces). So the mask is overlaid on the
// object as stored and the whole object written back, the way overlayMasked
// describes. Working on the raw JSON also carries back keys this client does
// not model, which a newer controller adds and a replace would otherwise
// erase.
//
// The v2 collections publish no per-id GET (see findByID), so the stored
// object comes from listPath. Fields the type marks read-only are taken off
// it first: the controller reports them and refuses them on a write.
func bareMasked[T any](ctx context.Context, c *ApiClient, listPath, itemPath, id string, d *T, fields []string) (*T, error) {
	masked, err := maskedBody(d, fields)
	if err != nil {
		return nil, err
	}

	stored, err := rawFindByID(ctx, c, listPath, id)
	if err != nil {
		return nil, err
	}
	if ro, ok := any(d).(interface{ readOnlyWire() []string }); ok {
		stored, err = withoutKeys(stored, ro.readOnlyWire())
		if err != nil {
			return nil, err
		}
	}

	merged, err := overlayMasked(stored, masked)
	if err != nil {
		return nil, err
	}
	return bareOne[T](ctx, c, http.MethodPut, itemPath, merged)
}

// rawFindByID reads one v2 object exactly as the controller stores it. The
// id sits in _id on most collections and in id on a few, so either matches.
func rawFindByID(ctx context.Context, c *ApiClient, listPath, id string) (json.RawMessage, error) {
	var items []json.RawMessage
	if err := c.do(ctx, http.MethodGet, listPath, nil, &items); err != nil {
		return nil, err
	}
	for _, raw := range items {
		var ids struct {
			UnderscoreID string `json:"_id"`
			ID           string `json:"id"`
		}
		if json.Unmarshal(raw, &ids) == nil && (ids.UnderscoreID == id || ids.ID == id) {
			return raw, nil
		}
	}
	return nil, &NotFoundError{Attr: "_id", Value: id}
}

// withoutKeys drops the named top-level keys from a JSON object.
func withoutKeys(raw json.RawMessage, keys []string) (json.RawMessage, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("unable to read the stored object: %w", err)
	}
	for _, k := range keys {
		delete(m, k)
	}
	return json.Marshal(m)
}

// findByID picks one v2 object out of a collection.
//
// The v2 resources publish no per-id GET -- that path answers HTTP 405 -- so
// reading one of them means listing them all and picking the match. idOf names
// the field carrying the id, which generics cannot reach on their own.
func findByID[T any](items []T, id string, idOf func(*T) string) (*T, error) {
	for i := range items {
		if idOf(&items[i]) == id {
			return &items[i], nil
		}
	}
	return nil, &NotFoundError{}
}

// deleteResource deletes one object. The empty object is the request body the
// controller expects; nothing in the response is worth decoding.
func deleteResource(ctx context.Context, c *ApiClient, path string) error {
	return c.do(ctx, http.MethodDelete, path, struct{}{}, nil)
}
