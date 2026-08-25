package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"go04-pet-adoption/internal/model"
	"go04-pet-adoption/internal/store"
)

var errPetStatusWrite = errors.New("injected pet status persistence failure")

type healthUpdateFailStore struct {
	store.Store
}

type healthTestClock struct{ now time.Time }

func (c healthTestClock) Now() time.Time { return c.now }

func (s healthUpdateFailStore) UpdatePet(context.Context, model.Pet) (model.Pet, error) {
	return model.Pet{}, errPetStatusWrite
}

func TestHealthAddDoesNotReportSuccessAfterPetStatusWriteFails(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 8, 25, 9, 30, 0, 0, time.UTC)
	mem := store.NewMemoryStore(func() time.Time { return now }, nil)
	pet, err := mem.CreatePet(ctx, model.Pet{
		ShelterID: "shelter-1",
		StaffID:   "staff-1",
		Name:      "豆包",
		Species:   model.SpeciesDog,
		Size:      model.SizeSmall,
		Status:    model.PetPublished,
	})
	if err != nil {
		t.Fatalf("create pet: %v", err)
	}

	svc := NewHealthService(healthUpdateFailStore{Store: mem}, healthTestClock{now: now})
	actor := model.User{ID: "staff-1", Role: model.RoleStaff, Status: model.UserActive, ShelterID: "shelter-1"}
	created, addErr := svc.Add(ctx, actor, pet.ID, model.HealthInput{
		Kind:       model.HealthVaccine,
		Title:      "年度狂犬疫苗",
		OccurredAt: now,
	})
	records, listErr := mem.ListHealthByPet(ctx, pet.ID)
	fresh, getErr := mem.GetPet(ctx, pet.ID)
	if listErr != nil || getErr != nil {
		t.Fatalf("inspect persisted state: list=%v get=%v", listErr, getErr)
	}
	if !errors.Is(addErr, errPetStatusWrite) || len(records) != 0 || fresh.Vaccinated || created.ID != "" {
		t.Fatalf("health update was reported as success after a partial write: error=%v created_id=%q health_records=%d vaccinated=%v; want error=%v, no committed health record, and unchanged pet status", addErr, created.ID, len(records), fresh.Vaccinated, errPetStatusWrite)
	}
}
