package clientcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"reflect"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
	"github.com/jumpsre/ainm/packages/clientcore/internal/client"
	"github.com/jumpsre/ainm/packages/sysproxy"
)

// The negative row IDs belong to proxy records. Kernel recovery uses 0, 1 and 2.
type proxyRow struct {
	id int64
	sysproxy.Record
	retained bool   // this attempt inherited a previous applied or partially applied entry
	Address  string `json:"address"`
}

type proxyJournal struct {
	store   *client.Store
	manager *sysproxy.Manager
	desktop string
	applied map[int64]string
	changed bool
	failure port.ProblemCode
}

func newProxyJournal(store *client.Store, manage bool) proxyJournal {
	p := proxyJournal{store: store, applied: make(map[int64]string)}
	p.restore()
	if manage {
		p.manager = sysproxy.New()
		p.desktop = os.Getenv("XDG_CURRENT_DESKTOP")
		if p.desktop == "" {
			p.desktop = "unknown desktop"
		}
	}
	return p
}

func (p *proxyJournal) supported() bool { return p.manager != nil && p.manager.Supported() }

func (p *proxyJournal) state(enabled bool) port.SystemProxyState {
	s := port.SystemProxyState{Enabled: enabled, Status: port.SystemProxyOff}
	for _, address := range p.applied {
		s.Address = address
		break
	}
	switch {
	case p.failure != "":
		s.Status, s.Problem = port.SystemProxyFailed, reason(p.failure)
	case p.changed:
		s.Status, s.Problem = port.SystemProxyChanged, reason(port.ProblemSystemProxyChanged)
	case p.manager != nil && !p.supported():
		s.Status = port.SystemProxyUnsupported
		s.Problem = &port.Problem{Code: port.ProblemSystemProxyUnsupported, Detail: p.desktop}
	case len(p.applied) > 0:
		s.Status = port.SystemProxyApplied
	}
	return s
}

func (p *proxyJournal) rows() ([]proxyRow, error) {
	rows, err := p.store.Query("SELECT id,record FROM system_changes WHERE kind='proxy' ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []proxyRow
	for rows.Next() {
		var r proxyRow
		var data []byte
		if err = rows.Scan(&r.id, &data); err != nil {
			return nil, err
		}
		// Invalid rows remain recoverable and do not prevent recovery of other services.
		if json.Unmarshal(data, &r) != nil {
			r.Record = sysproxy.Record{}
		}
		result = append(result, r)
	}
	return result, rows.Err()
}

func (p *proxyJournal) forget(row proxyRow, status sysproxy.Status) error {
	if status == sysproxy.Changed {
		log.Print("system proxy record changed externally")
		p.changed = true
	}
	delete(p.applied, row.id)
	_, err := p.store.Exec("DELETE FROM system_changes WHERE kind='proxy' AND id=?", row.id)
	return err
}

func (p *proxyJournal) restoreRow(row proxyRow) error {
	status, err := sysproxy.Restore(context.Background(), row.Record)
	if err != nil {
		return p.checkAfterFailure(row, err)
	}
	return p.forget(row, status)
}

// Keep the journal on a failed write, even when the read-back also fails.
func (p *proxyJournal) checkAfterFailure(row proxyRow, failure error) error {
	status, err := sysproxy.Check(context.Background(), row.Record)
	if err != nil {
		log.Print("system proxy read-back failed")
		return failure
	}
	switch status {
	case sysproxy.Changed, sysproxy.Missing:
		return p.forget(row, status)
	case sysproxy.Applied:
		p.applied[row.id] = row.Address
	default:
		delete(p.applied, row.id)
	}
	return failure
}

func (p *proxyJournal) restore() {
	p.failure = ""
	rows, err := p.rows()
	for _, row := range rows {
		err = errors.Join(err, p.restoreRow(row))
	}
	if err != nil {
		p.failure = port.ProblemSystemProxyRestore
	}
}

// Before replacing a journal entry, make sure an interruption can still be
// recovered with its two recorded values for every key. If the new port or
// bypass list differs, restore the old record before preparing its replacement.
func (p *proxyJournal) prepare(ctx context.Context, portNum int, hosts []string) ([]proxyRow, error) {
	wanted, err := p.manager.Prepare(ctx, portNum, hosts)
	if err != nil {
		return nil, err
	}
	type target struct{ backend, name string }
	index := make(map[target]int, len(wanted))
	prepared := make([]proxyRow, len(wanted))
	address := fmt.Sprintf("127.0.0.1:%d", portNum)
	for i, r := range wanted {
		prepared[i] = proxyRow{Record: r, Address: address}
		index[target{r.Backend, r.Target}] = i
	}
	old, err := p.rows()
	if err != nil {
		return nil, err
	}
	var next int64
	refresh := false
	for _, row := range old {
		next = min(next, row.id)
		r := row.Record
		i, found := index[target{r.Backend, r.Target}]
		if !found {
			if err := p.restoreRow(row); err != nil {
				p.failure = port.ProblemSystemProxyRestore
				return nil, err
			}
			refresh = true
			continue
		}
		var status sysproxy.Status
		if maps.Equal(r.Written, wanted[i].Written) {
			status, err = sysproxy.Check(ctx, r)
		} else {
			// With three distinct values (old, previous port, new port),
			// neither possible journal entry could recover an interrupted
			// switch. Return to the baseline under the existing entry first.
			status, err = sysproxy.Restore(context.WithoutCancel(ctx), r)
			if err != nil {
				if err = p.checkAfterFailure(row, err); err == nil {
					refresh = true
					continue
				}
				p.failure = port.ProblemSystemProxyRestore
			} else {
				delete(p.applied, row.id)
			}
		}
		if err != nil {
			return nil, err
		}
		if status == sysproxy.Changed || status == sysproxy.Missing {
			if err = p.forget(row, status); err != nil {
				return nil, err
			}
			refresh = true
			continue
		}
		prepared[i].id = row.id
		prepared[i].Original = r.Original
		prepared[i].retained = status == sysproxy.Applied || status == sysproxy.Mixed
	}
	if refresh {
		// A restore or external change altered the snapshot used by Prepare.
		return p.prepare(ctx, portNum, hosts)
	}
	tx, err := p.store.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	for i := range prepared {
		row := &prepared[i]
		if row.id == 0 {
			next--
			row.id = next
		}
		data, err := json.Marshal(row)
		if err != nil {
			return nil, err
		}
		if _, err = tx.Exec("INSERT OR REPLACE INTO system_changes(id,kind,record) VALUES(?,'proxy',?)", row.id, data); err != nil {
			return nil, err
		}
	}
	return prepared, tx.Commit()
}

func (p *proxyJournal) set(ctx context.Context, portNum int, hosts []string) {
	p.changed = false
	records, err := p.prepare(ctx, portNum, hosts)
	if err != nil {
		if p.failure != port.ProblemSystemProxyRestore {
			p.failure = port.ProblemSystemProxySet
		}
		return
	}
	p.changed = false
	p.failure = ""
	for i, row := range records {
		if err := sysproxy.Apply(ctx, []sysproxy.Record{row.Record}); err != nil {
			p.rollback(records, i, err)
			return
		}
		p.applied[row.id] = row.Address
	}
}

func (p *proxyJournal) rollback(rows []proxyRow, failed int, cause error) {
	p.failure = port.ProblemSystemProxySet
	var applyErr *sysproxy.ApplyError
	errors.As(cause, &applyErr)
	for i, row := range rows {
		var err error
		switch {
		case i == failed && (errors.Is(cause, sysproxy.ErrChanged) || (applyErr != nil && errors.Is(applyErr.Rollback, sysproxy.ErrChanged))):
			err = p.forget(row, sysproxy.Changed)
		case i == failed && applyErr != nil && applyErr.Rollback != nil:
			// Retain the service whose rollback failed for the next restore.
			err = p.checkAfterFailure(row, applyErr.Rollback)
		case i == failed && errors.Is(cause, context.DeadlineExceeded):
			// A timed-out command can have reached the desktop. Preserve its
			// ownership entry until the next explicit restore.
			err = p.checkAfterFailure(row, nil)
		case i >= failed && !row.retained:
			// Apply rolls back the service it attempted; later services were
			// never written. A new entry has no older changes to undo.
			err = p.forget(row, sysproxy.Original)
		default:
			err = p.restoreRow(row)
		}
		if err != nil {
			p.failure = port.ProblemSystemProxyRestore
		}
	}
}

func (p *proxyJournal) check(ctx context.Context) {
	if len(p.applied) == 0 {
		return
	}
	rows, err := p.rows()
	if err != nil {
		log.Print("system proxy journal read failed")
		return
	}
	for _, row := range rows {
		if _, ok := p.applied[row.id]; !ok {
			continue
		}
		status, err := sysproxy.Check(ctx, row.Record)
		if err != nil {
			log.Print("system proxy read failed")
			continue
		}
		if status == sysproxy.Changed || status == sysproxy.Missing {
			if p.forget(row, status) != nil {
				p.failure = port.ProblemSystemProxyRestore
			}
		}
	}
}

// Callers hold proxyMu; platform operations never hold the snapshot mutex.
func (c *core) publishProxy() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.publishProxyLocked(c.s.SystemProxy.Enabled)
}

func (c *core) publishProxyLocked(enabled bool) {
	s := c.proxy.state(enabled)
	if !reflect.DeepEqual(c.s.SystemProxy, s) {
		c.s.SystemProxy = s
		c.changed()
	}
}

func (c *core) restoreProxy() {
	if c.proxy.supported() {
		c.proxy.restore()
		c.publishProxy()
	}
}

func (c *core) restoreIdleProxy() {
	c.proxyMu.Lock()
	defer c.proxyMu.Unlock()
	c.mu.Lock()
	idle := c.active == nil || c.s.Connection.State == port.StateConnecting
	c.mu.Unlock()
	if idle {
		c.restoreProxy()
	}
}

func (c *core) watchProxy() {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-t.C:
			c.proxyMu.Lock()
			c.proxy.check(c.ctx)
			c.publishProxy()
			c.proxyMu.Unlock()
		}
	}
}

func (c *core) SetSystemProxyEnabled(ctx context.Context, enabled bool) error {
	ctx, end, err := c.begin(ctx)
	if err != nil {
		return err
	}
	defer end()
	c.proxyMu.Lock()
	defer c.proxyMu.Unlock()
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = c.store.SetSystemProxyEnabled(enabled); err != nil {
		return public(err)
	}
	c.mu.Lock()
	a, b, local := c.active, c.bundle, c.s.LocalProxy
	live := c.s.Connection.State == port.StateConnected || c.s.Connection.State == port.StateReconnecting
	c.mu.Unlock()
	if c.proxy.supported() {
		switch {
		case !enabled:
			c.proxy.restore()
		case live && local != nil && a.ctx.Err() == nil:
			setCtx, cancel := context.WithCancel(ctx)
			stop := context.AfterFunc(a.ctx, cancel)
			c.proxy.set(setCtx, local.Port, b.ControlPlane.APIHosts)
			if ctx.Err() != nil || a.ctx.Err() != nil {
				c.proxy.restore()
			}
			stop()
			cancel()
		}
	}
	c.mu.Lock()
	c.publishProxyLocked(enabled)
	c.mu.Unlock()
	return ctx.Err()
}
