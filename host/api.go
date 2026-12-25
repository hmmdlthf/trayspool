package host

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/hmmdlthf/trayspool/models"
	"github.com/hmmdlthf/trayspool/protocol"
	"github.com/hmmdlthf/trayspool/store"
)

const testPrintTimeout = 60 * time.Second

// printerResult is one printer as the UI's printers list shows it.
type printerResult struct {
	Name           string   `json:"name"`
	Default        bool     `json:"default"`
	Receipt        bool     `json:"receipt"`
	RollMM         int      `json:"rollMM"`
	Roles          []string `json:"roles"`
	Driver         string   `json:"driver"`
	SuggestReceipt bool     `json:"suggestReceipt"`
	SuggestRollMM  int      `json:"suggestRollMM"`
	Label          bool     `json:"label"`
	Model          string   `json:"model"`
	Dots           int      `json:"dots"`
	SuggestModel   string   `json:"suggestModel"`
	protocol.LabelSettings
}

type statusAnswer struct {
	Version    string   `json:"version"`
	Addrs      []string `json:"addrs"`
	Secure     bool     `json:"secure"`
	StartError string   `json:"startError"`
}

// Call runs one request from the UI, {"method":"…","params":{…}}, and answers {"result":…} or
// {"error":"…"}.
func (h *Host) Call(req []byte) []byte {
	var r struct {
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	var res any
	err := json.Unmarshal(req, &r)
	if err != nil {
		err = fmt.Errorf("the request is not valid: %w", err)
	} else {
		res, err = h.call(r.Method, r.Params)
	}
	var out []byte
	if err != nil {
		out, _ = json.Marshal(struct {
			Error string `json:"error"`
		}{err.Error()})
		return out
	}
	out, err = json.Marshal(struct {
		Result any `json:"result"`
	}{res})
	if err != nil {
		out, _ = json.Marshal(struct {
			Error string `json:"error"`
		}{err.Error()})
	}
	return out
}

// params decodes a request's params into v; missing params leave v as it is.
func params(raw json.RawMessage, v any) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("the params are not valid: %w", err)
	}
	return nil
}

func (h *Host) call(method string, raw json.RawMessage) (any, error) {
	switch method {
	case "status":
		return h.status(), nil
	case "retryStart":
		return nil, h.retryStart()
	case "printers":
		return h.printers()
	case "models":
		return models.All(), nil
	case "setup":
		var p protocol.PrinterSetup
		if err := params(raw, &p); err != nil {
			return nil, err
		}
		b, err := h.current()
		if err != nil {
			return nil, err
		}
		return nil, b.Setup(p)
	case "preview":
		var p protocol.Preview
		if err := params(raw, &p); err != nil {
			return nil, err
		}
		b, err := h.current()
		if err != nil {
			return nil, err
		}
		return b.Preview(p)
	case "setReceipt":
		var p struct {
			Name   string `json:"name"`
			RollMM int    `json:"rollMM"`
		}
		return withStore(h, raw, &p, func(st *store.Store) error {
			return st.SetReceipt(store.ReceiptPrinter{Name: p.Name, RollMM: p.RollMM})
		})
	case "unsetReceipt":
		var p struct {
			Name string `json:"name"`
		}
		return withStore(h, raw, &p, func(st *store.Store) error { return st.UnsetReceipt(p.Name) })
	case "roles":
		st, err := h.store()
		if err != nil {
			return nil, err
		}
		set := st.RoleMap()
		out := make(map[string]string, len(protocol.Roles))
		for _, r := range protocol.Roles {
			out[r] = set[r]
		}
		return out, nil
	case "setRole":
		var p struct {
			Role    string `json:"role"`
			Printer string `json:"printer"`
		}
		return withStore(h, raw, &p, func(st *store.Store) error {
			if !slices.Contains(protocol.Roles, p.Role) {
				return fmt.Errorf("%q is not a role", p.Role)
			}
			if p.Printer == "" {
				return st.UnsetRole(p.Role)
			}
			return st.SetRolePrinter(p.Role, p.Printer)
		})
	case "sites":
		st, err := h.store()
		if err != nil {
			return nil, err
		}
		return st.Sites(), nil
	case "setSite":
		var p struct {
			Origin   string         `json:"origin"`
			Decision store.Decision `json:"decision"`
		}
		return changeSite(h, raw, &p, func() (string, error) {
			st, err := h.store()
			if err != nil {
				return "", err
			}
			return p.Origin, st.SetSite(p.Origin, p.Decision)
		}, func() bool { return p.Decision == store.Blocked })
	case "removeSite":
		var p struct {
			Origin string `json:"origin"`
		}
		return changeSite(h, raw, &p, func() (string, error) {
			st, err := h.store()
			if err != nil {
				return "", err
			}
			return p.Origin, st.RemoveSite(p.Origin)
		}, func() bool { return true })
	case "history":
		var p struct {
			Limit int `json:"limit"`
		}
		if err := params(raw, &p); err != nil {
			return nil, err
		}
		if p.Limit <= 0 {
			p.Limit = historyMax
		}
		return h.hist.List(p.Limit), nil
	case "clearHistory":
		return nil, h.hist.Clear()
	case "testPrint":
		var p struct {
			Printer string `json:"printer"`
		}
		if err := params(raw, &p); err != nil {
			return nil, err
		}
		b, err := h.current()
		if err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(context.Background(), testPrintTimeout)
		defer cancel()
		return nil, b.TestPrint(ctx, p.Printer)
	case "previewReceipt":
		var p struct {
			RollMM int `json:"rollMM"`
		}
		if err := params(raw, &p); err != nil {
			return nil, err
		}
		b, err := h.current()
		if err != nil {
			return nil, err
		}
		png, err := b.PreviewReceipt(p.RollMM)
		if err != nil {
			return nil, err
		}
		return map[string]string{"png": base64.StdEncoding.EncodeToString(png)}, nil
	case "autostart":
		if h.c.AutoStart == nil {
			return false, nil
		}
		return h.c.AutoStart.Enabled()
	case "setAutostart":
		var p struct {
			On bool `json:"on"`
		}
		if err := params(raw, &p); err != nil {
			return nil, err
		}
		if h.c.AutoStart == nil {
			return nil, errors.New("starting with Windows is not available")
		}
		return nil, h.c.AutoStart.Set(p.On)
	case "update":
		if h.c.Updates == nil {
			return UpdateStatus{State: "off"}, nil
		}
		return h.c.Updates.Status(), nil
	case "checkUpdate":
		if h.c.Updates == nil {
			return nil, errors.New("updates are not available")
		}
		return nil, h.c.Updates.Check(h.updCtx)
	case "applyUpdate":
		if h.c.Updates == nil {
			return nil, errors.New("updates are not available")
		}
		return nil, h.c.Updates.Apply()
	}
	return nil, errors.New("unknown method")
}

// withStore decodes params into p and runs fn with the store.
func withStore(h *Host, raw json.RawMessage, p any, fn func(*store.Store) error) (any, error) {
	if err := params(raw, p); err != nil {
		return nil, err
	}
	st, err := h.store()
	if err != nil {
		return nil, err
	}
	return nil, fn(st)
}

// changeSite decodes params into p and runs change, which changes a site and returns its
// origin. When revoke says so, the site's open connections are closed. The UI is sent sites.
func changeSite(h *Host, raw json.RawMessage, p any, change func() (string, error), revoke func() bool) (any, error) {
	if err := params(raw, p); err != nil {
		return nil, err
	}
	origin, err := change()
	if err != nil {
		return nil, err
	}
	if revoke() {
		if b, err := h.current(); err == nil {
			b.Revoke(origin)
		}
	}
	h.emitSites()
	return nil, nil
}

func (h *Host) status() statusAnswer {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := statusAnswer{Version: h.c.Version, Addrs: []string{}, StartError: h.startErr}
	if h.cancel != nil {
		s.Addrs = h.bridge.Addrs()
		s.Secure = h.secure
	}
	return s
}

func (h *Host) printers() ([]printerResult, error) {
	b, err := h.current()
	if err != nil {
		return nil, err
	}
	ps, err := b.Printers()
	if err != nil {
		return nil, err
	}
	out := make([]printerResult, len(ps))
	for i, p := range ps {
		suggest, roll := SuggestReceipt(p.Name, p.Driver)
		roles := p.Roles
		if roles == nil {
			roles = []string{}
		}
		out[i] = printerResult{Name: p.Name, Default: p.Default, Receipt: p.Receipt, RollMM: p.RollMM,
			Roles: roles, Driver: p.Driver, SuggestReceipt: suggest, SuggestRollMM: roll,
			Label: p.Label, Model: p.Model, Dots: p.Dots, SuggestModel: p.SuggestModel, LabelSettings: p.LabelSettings}
	}
	return out, nil
}
