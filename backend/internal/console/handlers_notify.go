package console

import (
	"net/http"

	"moshiro/backend/internal/httpx"
	"moshiro/backend/internal/notify"
)

func (c *Console) getNotify(_ *http.Request) (httpx.Result, error) {
	return httpx.OK(c.notify.View()), nil
}

func (c *Console) saveNotify(r *http.Request) (httpx.Result, error) {
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	var input notify.UpdateInput
	if err := httpx.DecodeJSON(r, &input, 4096); err != nil {
		return httpx.Result{}, err
	}
	view, err := c.notify.Save(r.Context(), input)
	if err != nil {
		return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "invalid_request")
	}
	_ = c.audit.Record(r.Context(), nil, auditEvent{
		Action: "notify_updated",
		Actor:  actor.Username,
		Detail: view.Provider,
	})
	return httpx.OK(view), nil
}

func (c *Console) testNotify(r *http.Request) (httpx.Result, error) {
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	status, err := c.notify.SendTest(r.Context(), actor.Username)
	if err != nil {
		return httpx.OK(map[string]any{
			"ok":      false,
			"status":  status,
			"message": err.Error(),
		}), nil
	}
	return httpx.OK(map[string]any{
		"ok":      true,
		"status":  status,
		"message": "测试通知已发送",
	}), nil
}

func (c *Console) clearNotifyPending(r *http.Request) (httpx.Result, error) {
	if _, err := c.requireAdminActor(r.Context()); err != nil {
		return httpx.Result{}, err
	}
	return httpx.OK(c.notify.ClearPending()), nil
}
