package chatbridge

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/coredbridge"
)

var _ coredbridge.CoredBridge = (*ChatBridge)(nil)

func (*ChatBridge) Name() string { return "ChatBridge" }

// One serial worker per binding. Network receipts are queued independently,
// so retrying an outbound message cannot cause a second dispatch.
func (b *ChatBridge) Run(ctx context.Context) error {
	defer b.Close()
	for ctx.Err() == nil {
		moved, err := b.step(ctx)
		sent, e := b.deliver(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil || e != nil {
			log.Print("ChatBridge: storage or delivery failure; retrying")
		} else if moved || sent {
			continue
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return ctx.Err()
}
func (b *ChatBridge) step(ctx context.Context) (bool, error) {
	var id string
	err := b.db.QueryRow("SELECT id FROM requests WHERE due<=? ORDER BY due,rowid LIMIT 1", b.now().Unix()).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	r, p, err := b.fetch(id)
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	switch p {
	case "new":
		err = b.begin(ctx, r)
	case "waiting":
		err = b.stop(r, "审批已超时，请重新发起。")
	case "ready":
		err = b.start(ctx, r)
	case "dispatching", "tracking", "unknown":
		err = b.track(r, p)
	default:
		err = errors.New("invalid state")
	}
	if err != nil {
		_, _ = b.db.Exec("UPDATE requests SET due=? WHERE id=?", b.now().Unix()+5, id)
	}
	return true, err
}

func (b *ChatBridge) deliver(ctx context.Context) (bool, error) {
	var data []byte
	var attempts int
	var req string
	err := b.db.QueryRow("SELECT request,data,attempts FROM deliveries WHERE due<=? ORDER BY rowid LIMIT 1", b.now().Unix()).Scan(&req, &data, &attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var d Delivery
	if err = json.Unmarshal(data, &d); err != nil {
		return false, err
	}
	r, p, err := b.fetch(req)
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	skip := false
	if r.Rehearsal && p != "waiting" {
		o, e := b.h.Identity(ctx, "", b.cfg.Owner, "task")
		if e != nil {
			err = e
		} else if o.ID != r.OwnerID || o.User != r.Approver || !o.Call || !o.Approve || d.OpenID != o.ID || d.ReplyTo != "" {
			skip = true
		}
	} else if d.OpenID != "" && d.OpenID == r.OwnerID {
		skip = p != "waiting" || b.now().Unix() >= r.Expires
		if !skip {
			o, e := b.h.Identity(ctx, "", b.cfg.Owner, r.Action)
			if e != nil {
				err = e
			} else if o.ID != r.OwnerID || o.User != r.Approver || !o.Call || !o.Approve || r.Agent != b.cfg.Agent || r.Scope != b.cfg.Scope {
				if e = b.stop(r, "负责人权限或绑定已变化，审批请求已撤销。"); e != nil {
					return false, e
				}
				skip = true
			}
		}
	} else if d.OpenID != "" && r.User != "" {
		u, e := b.h.Identity(ctx, r.Sender, "", r.Action)
		if e != nil {
			err = e
		} else if !u.Read || u.User != r.User || u.ID != d.OpenID {
			d = Delivery{Key: d.Key, OpenID: d.OpenID, Text: "账号绑定或权限已变化，未发送详情。请联系管理员。"}
		}
	}
	if !skip && err == nil {
		err = b.h.Send(ctx, d)
		if err == nil {
			log.Printf("ChatBridge: delivered request=%s phase=%s", req, p)
		}
	}
	if err != nil {
		attempts++
		due := b.now().Unix() + 1<<min(attempts, 8)
		if attempts >= 10 {
			if d.OpenID != "" && d.OpenID == r.OwnerID && p == "waiting" {
				if e := b.stop(r, "审批消息多次投递失败，请联系负责人检查机器人可用范围。"); e != nil {
					return false, e
				}
			}
			due = never
			log.Printf("ChatBridge: delivery failed, retained for inspection request=%s", req)
		}
		_, e := b.db.Exec("UPDATE deliveries SET attempts=?,due=? WHERE id=?", attempts, due, d.Key)
		return true, errors.Join(err, e)
	}
	_, err = b.db.Exec("DELETE FROM deliveries WHERE id=?", d.Key)
	return true, err
}
