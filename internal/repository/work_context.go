package repository

import "github.com/friddle-self-recursive-agent/core_system_workservice/internal/workcontext"

func (r *SQLiteRepo) WorkContextLibrary(warn func(error)) (*workcontext.Library, error) {
	if r.mongo != nil {
		return workcontext.NewMongo(r.mongo.Database, warn)
	}
	return workcontext.New(r.db, warn)
}
