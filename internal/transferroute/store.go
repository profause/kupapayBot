package transferroute

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/profause/kupapaybot/pkg/database"
	"github.com/uptrace/bun"
)

// ErrNotFound means the bot has no route for a transfer reference. Unknown
// references are ignored rather than guessed at.
var ErrNotFound = errors.New("transfer route not found")

// Route maps a core-API transfer reference back to the WhatsApp number that
// started it. It carries no amounts or statuses: those always come from the
// core API.
type Route struct {
	ID              uuid.UUID `json:"id"`
	TransferRef     string    `json:"transferRef"`
	WaID            string    `json:"waId"`
	OfferID         string    `json:"offerId"`
	ClientReference string    `json:"clientReference"`
	CreatedAt       time.Time `json:"createdAt"`
}

type RouteModel struct {
	bun.BaseModel `bun:"table:transfer_routes,alias:transfer_route"`

	ID              uuid.UUID `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TransferRef     string    `bun:"transfer_ref,notnull,type:varchar,unique"`
	WaID            string    `bun:"wa_id,notnull,type:varchar"`
	OfferID         string    `bun:"offer_id,type:varchar"`
	ClientReference string    `bun:"client_reference,type:varchar"`
	CreatedAt       time.Time `bun:"created_at,type:timestamp,notnull,nullzero,default:current_timestamp"`
}

func (m *RouteModel) toRoute() *Route {
	return &Route{
		ID:              m.ID,
		TransferRef:     m.TransferRef,
		WaID:            m.WaID,
		OfferID:         m.OfferID,
		ClientReference: m.ClientReference,
		CreatedAt:       m.CreatedAt,
	}
}

type Store struct {
	db *bun.DB
}

func NewStore(db *database.PostgresSQL) (*Store, error) {
	if db == nil || db.DB == nil {
		return nil, errors.New("transfer route database is required")
	}

	store := &Store{db: db.DB}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if _, err := store.db.NewCreateTable().
		Model((*RouteModel)(nil)).
		IfNotExists().
		Exec(ctx); err != nil {
		return nil, fmt.Errorf("create transfer_routes table: %w", err)
	}
	if _, err := store.db.NewCreateIndex().
		Model((*RouteModel)(nil)).
		Index("transfer_routes_wa_id_idx").
		Column("wa_id").
		IfNotExists().
		Exec(ctx); err != nil {
		return nil, fmt.Errorf("create transfer_routes_wa_id_idx: %w", err)
	}
	return store, nil
}

// Remember is idempotent on the transfer reference, so a retried transfer
// creation cannot create a second route.
func (s *Store) Remember(ctx context.Context, route Route) error {
	model := &RouteModel{
		TransferRef:     route.TransferRef,
		WaID:            route.WaID,
		OfferID:         route.OfferID,
		ClientReference: route.ClientReference,
	}
	if _, err := s.db.NewInsert().
		Model(model).
		On("CONFLICT (transfer_ref) DO NOTHING").
		Exec(ctx); err != nil {
		return fmt.Errorf("remember transfer route: %w", err)
	}
	return nil
}

func (s *Store) GetByRef(ctx context.Context, transferRef string) (*Route, error) {
	model := new(RouteModel)
	err := s.db.NewSelect().
		Model(model).
		Where("transfer_route.transfer_ref = ?", transferRef).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("select transfer route: %w", err)
	}
	return model.toRoute(), nil
}
