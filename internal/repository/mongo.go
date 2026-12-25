package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/mongodocs"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/mongo/readconcern"
)

type mongoStore struct{ *mongo.Database }

func OpenMongoDB(conf mongodocs.Config, sch *scheme.Scheme, opts *Options, seedRoot string) (*SQLiteRepo, error) {
	if sch == nil {
		return nil, errors.New("repository: missing scheme")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	db, err := conf.Connect(ctx)
	if err != nil {
		return nil, err
	}
	m := &mongoStore{db}
	r := &SQLiteRepo{mongo: m, sch: sch, reqs: make(chan *writeReq), stop: make(chan struct{}), done: make(chan struct{}), subs: map[chan string]struct{}{}}
	if opts != nil {
		r.opts = *opts
	}
	if err = mongodocs.Ready(ctx, db); err == nil {
		// Reserve the database before opening it so an offline copier cannot race startup.
		_, err = db.Collection("docs_state").UpdateOne(ctx, bson.M{"_id": "migration", "status": "verified"}, bson.M{"$setOnInsert": bson.M{"status": "verified"}}, options.UpdateOne().SetUpsert(true))
	}
	if err == nil {
		err = mongodocs.EnsureIndexes(ctx, db)
	}
	if err == nil && seedRoot != "" {
		_, err = r.SeedFromLayout(seedRoot)
	}
	if err != nil {
		m.close()
		return nil, err
	}
	go r.processWrites()
	return r, nil
}

func (m *mongoStore) close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return m.Client().Disconnect(ctx)
}

// A no-op aborts the transaction to roll back the sequence reservation as well.
var errMongoNoChange = errors.New("unchanged MongoDB record")

// Serialize read-modify-write operations across processes, including reference scans.
// The sequence increment rolls back with the transaction. Notifications run after commit.
func (m *mongoStore) transaction(ctx context.Context, sequence string, f func(context.Context, int64) error) error {
	s, err := m.Client().StartSession()
	if err != nil {
		return err
	}
	defer s.EndSession(context.Background())
	_, err = s.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		var next struct{ Seq int64 }
		err := m.Collection("docs_state").FindOneAndUpdate(ctx, bson.M{"_id": sequence}, bson.M{"$inc": bson.M{"seq": int64(1)}}, options.FindOneAndUpdate().SetUpsert(true).SetReturnDocument(options.After)).Decode(&next)
		if err != nil {
			return nil, err
		}
		return nil, f(ctx, next.Seq)
	}, options.Transaction().SetReadConcern(readconcern.Snapshot()))
	if errors.Is(err, errMongoNoChange) {
		return nil
	}
	return err
}

type mongoDoc struct {
	Kind, Scope, Name, Content string
	RV                         int64  `bson:"resource_version"`
	UpdatedAt                  string `bson:"updated_at"`
}

func docKey(kind, scope, name string) bson.M {
	return bson.M{"kind": kind, "scope": scope, "name": name}
}

func (m *mongoStore) current(ctx context.Context, key bson.M) (mongoDoc, error) {
	var row mongoDoc
	err := m.Collection("doc").FindOne(ctx, key).Decode(&row)
	if errors.Is(err, mongo.ErrNoDocuments) {
		err = ErrNotFound
	}
	return row, err
}

func (m *mongoStore) historyEntry(ctx context.Context, d mongoDoc, id int64, manager string) error {
	h := docKey(d.Kind, d.Scope, d.Name)
	h["rev"], h["content"], h["id"], h["field_manager"], h["applied_at"] = d.RV, d.Content, id, manager, stampNow()
	_, err := m.Collection("doc_history").InsertOne(ctx, h)
	return err
}

func (m *mongoStore) save(ctx context.Context, o *Object, rv, id int64, content []byte, manager string) error {
	d := mongoDoc{o.Kind, o.Scope, o.Name, string(content), rv, stampNow()}
	if _, err := m.Collection("doc").ReplaceOne(ctx, docKey(o.Kind, o.Scope, o.Name), d, options.Replace().SetUpsert(true)); err != nil {
		return err
	}
	if rv == 0 {
		return nil
	}
	return m.historyEntry(ctx, d, id, manager)
}

func (r *SQLiteRepo) mongoWrite(req *writeReq, canon string, unversioned bool, encode func(int64) ([]byte, error)) (int64, string, error) {
	o, m := req.o, r.mongo
	var rv int64
	var action string
	var out []byte
	err := m.transaction(req.ctx, "doc_history", func(ctx context.Context, id int64) error {
		d, err := m.current(ctx, docKey(o.Kind, o.Scope, o.Name))
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		rv = d.RV
		action, err = planDocWrite(o, canon, d.Content, d.RV, err == nil, unversioned)
		if action == "noop" {
			return errMongoNoChange
		}
		if err != nil {
			return err
		}
		rv++
		out, err = encode(rv)
		if err != nil {
			return err
		}
		return m.save(ctx, o, rv, id, out, req.fm)
	})
	if err != nil {
		var conflict *ConflictError
		if errors.As(err, &conflict) {
			r.logApply(o, conflict.Current, "conflict", req)
		}
		return 0, "", err
	}
	if action == "noop" {
		r.logApply(o, rv, "noop", req)
		return rv, action, nil
	}
	r.opts.committed(Object{Kind: o.Kind, Scope: o.Scope, Name: o.Name, ResourceVersion: rv, Content: out})
	r.logApply(o, rv, "ok", req)
	r.broadcast(fmt.Sprint(rv))
	return rv, action, nil
}

func (r *SQLiteRepo) mongoDelete(req *writeReq) (int64, error) {
	m, d := r.mongo, req.del
	obj := Object{Kind: d.kind, Scope: d.scope, Name: d.name}
	var rv int64
	err := m.transaction(req.ctx, "doc_history", func(ctx context.Context, id int64) error {
		ref := d.kind + "/" + d.scope + "/" + d.name
		err := m.Collection("builtin_revision").FindOne(ctx, bson.M{"ref": ref, "rev": 1}).Err()
		if err == nil {
			return ErrBuiltin
		}
		if !errors.Is(err, mongo.ErrNoDocuments) {
			return err
		}
		switch d.kind {
		case schemelib.KindProvider, schemelib.KindCapability, schemelib.KindServiceDesc, schemelib.KindSystemScheme:
			filter := bson.M{"kind": bson.M{"$nin": bson.A{"SessionLog", "Report", "Judge", "DocumentDiff", "User", "Task", "ChangePlan"}}}
			if err := m.eachDoc(ctx, filter, options.Find(), func(row mongoDoc) error {
				return checkReferences(ref, d.kind, d.scope, row.Kind, row.Scope, row.Name, []byte(row.Content))
			}); err != nil {
				return err
			}
		}
		key := docKey(d.kind, d.scope, d.name)
		row, err := m.current(ctx, key)
		if err != nil {
			return err
		}
		rv = row.RV
		if d.expectRV > 0 && d.expectRV != rv {
			return &ConflictError{Kind: d.kind, Scope: d.scope, Name: d.name, Expected: d.expectRV, Current: rv}
		}
		hist := docKey(d.kind, d.scope, d.name)
		hist["rev"] = rv
		err = m.Collection("doc_history").FindOne(ctx, hist).Err()
		if errors.Is(err, mongo.ErrNoDocuments) {
			err = m.historyEntry(ctx, row, id, "console:delete:"+req.fm)
		}
		if err != nil {
			return err
		}
		_, err = m.Collection("doc").DeleteOne(ctx, key)
		return err
	})
	if err != nil {
		var conflict *ConflictError
		if errors.As(err, &conflict) {
			r.logApply(&obj, rv, "conflict", req)
		}
		if errors.Is(err, ErrNotFound) {
			r.logApply(&obj, 0, "delete-missing", req)
		}
		return 0, err
	}
	r.opts.committed(obj)
	r.logApply(&obj, rv, "deleted", req)
	r.broadcast(fmt.Sprint(rv))
	return rv, nil
}
