package repo

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"

	"vocalflow/api/internal/models"
)

// WriteAudit appends one audit event outside a transaction. Money writes use
// writeAudit inside their transaction instead, so the audit cannot outlive a
// rolled-back change.
func (r *Repo) WriteAudit(ctx context.Context, e models.AuditEvent) error {
	return r.insertAudit(ctx, e)
}

func (r *Repo) insertAudit(ctx context.Context, e models.AuditEvent) error {
	if e.ID.IsZero() {
		e.ID = primitive.NewObjectID()
	}
	if e.At.IsZero() {
		e.At = time.Now().UTC()
	}
	_, err := r.db.Collection("audit_log").InsertOne(ctx, e)
	return err
}

// writeAudit appends one audit event inside an existing transaction.
func (r *Repo) writeAudit(sc mongo.SessionContext, e models.AuditEvent) error {
	if e.ID.IsZero() {
		e.ID = primitive.NewObjectID()
	}
	if e.At.IsZero() {
		e.At = time.Now().UTC()
	}
	_, err := r.db.Collection("audit_log").InsertOne(sc, e)
	return err
}
