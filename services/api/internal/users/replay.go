package users

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jumpsre/ainm/services/api/internal/auth"
)

const createOperation = "createUser"

func create(r *request) (any, error) {
	f, raw, err := decode(r, true)
	if err != nil {
		return nil, err
	}
	keys := r.C.Request.Header.Values("Idempotency-Key")
	if len(keys) == 0 {
		return insertUser(r, uuid.Must(uuid.NewV7()), f)
	}
	key := keys[0]
	if len(keys) != 1 || utf8.RuneCountInString(key) < 8 || utf8.RuneCountInString(key) > 128 {
		return nil, invalid
	}
	canonical, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	hash := sha256.Sum256(canonical)
	// Authentication locks the administrator until commit, including the user
	// insert, its audit event and this receipt. Store only the resource ID.
	var operation string
	var storedHash []byte
	var resourceID *string
	err = r.Tx.QueryRow(r, `SELECT operation,request_hash,response_body->>'user_id'
    FROM idempotency_keys WHERE admin_id=$1 AND key=$2`, r.Admin.ID, key).Scan(&operation, &storedHash, &resourceID)
	if err == nil {
		if operation == createOperation && bytes.Equal(hash[:], storedHash) && resourceID != nil {
			return nil, auth.ProblemWithDetails(409, "ALREADY_EXISTS", map[string]string{"user_id": *resourceID})
		}
		return nil, exists
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	id := uuid.Must(uuid.NewV7())
	response, err := insertUser(r, id, f)
	if err != nil {
		return nil, err
	}
	_, err = r.Tx.Exec(r, `INSERT INTO idempotency_keys(admin_id,key,operation,request_hash,response_body)
    VALUES($1,$2,$3,$4,jsonb_build_object('user_id',$5::uuid))`, r.Admin.ID, key, createOperation, hash[:], id)
	return response, err
}
