package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"go04-pet-adoption/internal/auth"
	"go04-pet-adoption/internal/model"
	"go04-pet-adoption/internal/service"
	"go04-pet-adoption/internal/store"
)

// healthUpdateFailingStore 包裹 MemoryStore，在 UpdatePet 时注入错误，
// 模拟"宠物状态持久化失败"的后半段故障，用于验证 HealthService.Add 不会
// 留下半条业务状态（已建健康记录但 Vaccinated/Sterilized 未翻）。
type healthUpdateFailingStore struct {
	store.Store
	updatePetErr error
}

func (s *healthUpdateFailingStore) UpdatePet(ctx context.Context, p model.Pet) (model.Pet, error) {
	return model.Pet{}, s.updatePetErr
}

// TestHealthAddRollsBackOnPetStatusFailure 验证：新增疫苗/绝育记录时若宠物汇总状态
// 更新失败，已建的健康记录必须被回滚，Add 返回错误，不能留下
// "health_records=1 且 vaccinated=false" 的互相矛盾状态。
func TestHealthAddRollsBackOnPetStatusFailure(t *testing.T) {
	ctx := context.Background()
	mem := store.NewMemoryStore(time.Now, nil)
	hasher := auth.NewPasswordHasher()
	sessions := auth.NewSessionManager(time.Hour)

	const shelterID = "sh-1"
	if _, err := mem.CreateShelter(ctx, model.Shelter{ID: shelterID, Name: "站", Status: model.ShelterActive}); err != nil {
		t.Fatal(err)
	}
	salt, hash, it, err := hasher.Hash("staff1234")
	if err != nil {
		t.Fatal(err)
	}
	staff, err := mem.CreateUser(ctx, model.User{
		Username: "staff", PasswordHash: hash, PasswordSalt: salt, Iterations: it,
		Role: model.RoleStaff, Status: model.UserActive, DisplayName: "员工",
		ShelterID: shelterID, CreditScore: 80,
	})
	if err != nil {
		t.Fatal(err)
	}

	pet, err := mem.CreatePet(ctx, model.Pet{
		ShelterID: shelterID, StaffID: staff.ID, Name: "橘子",
		Species: model.SpeciesCat, Size: model.SizeSmall, Sex: model.SexFemale,
		Story: "未疫苗未绝育", MinAdopterAge: 18, Status: model.PetPublished,
	})
	if err != nil {
		t.Fatal(err)
	}

	petStatusErr := errors.New("injected pet status persistence failure")
	failingStore := &healthUpdateFailingStore{Store: mem, updatePetErr: petStatusErr}
	svc := service.NewServices(failingStore, hasher, sessions, nil, 3)

	occurredAt := time.Now()
	if _, err := svc.Health.Add(ctx, staff, pet.ID, model.HealthInput{
		Kind: model.HealthVaccine, Title: "狂犬疫苗", OccurredAt: occurredAt,
	}); !errors.Is(err, petStatusErr) {
		t.Fatalf("Add should surface pet status failure: got err=%v", err)
	}

	// 没有半条业务状态：健康记录被回滚，宠物仍为未接种。
	records, err := mem.ListHealthByPet(ctx, pet.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 0 {
		t.Fatalf("health record should be rolled back: got count=%d", len(records))
	}
	fresh, err := mem.GetPet(ctx, pet.ID)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.Vaccinated {
		t.Fatalf("pet should remain unvaccinated after rollback")
	}

	// 绝育记录同理。
	if _, err := svc.Health.Add(ctx, staff, pet.ID, model.HealthInput{
		Kind: model.HealthSterilize, Title: "绝育手术", OccurredAt: occurredAt,
	}); !errors.Is(err, petStatusErr) {
		t.Fatalf("Add should surface pet status failure: got err=%v", err)
	}
	records, err = mem.ListHealthByPet(ctx, pet.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 0 {
		t.Fatalf("health record should be rolled back: got count=%d", len(records))
	}
	fresh, err = mem.GetPet(ctx, pet.ID)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.Sterilized {
		t.Fatalf("pet should remain unsterilized after rollback")
	}
}

// TestHealthAddSucceedsAndFlipsStatus 验证正常路径：新增疫苗记录成功后，
// 健康记录与宠物汇总状态（Vaccinated）同时生效，两个页面数据一致。
func TestHealthAddSucceedsAndFlipsStatus(t *testing.T) {
	ctx, svc, mem, hasher := setup(t)
	sh, err := mem.CreateShelter(ctx, model.Shelter{Name: "站", Status: model.ShelterActive})
	if err != nil {
		t.Fatal(err)
	}
	staff := mustStaff(t, ctx, mem, hasher, "sthealth", sh.ID)
	pet, err := svc.Pet.Create(ctx, staff, model.PetInput{
		Name: "小白", Species: model.SpeciesCat, Size: model.SizeSmall, Sex: model.SexMale,
		AgeMonths: 6, Story: "未疫苗未绝育", MinAdopterAge: 18, Publish: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	occurredAt := time.Now()
	rec, err := svc.Health.Add(ctx, staff, pet.ID, model.HealthInput{
		Kind: model.HealthVaccine, Title: "三联疫苗", OccurredAt: occurredAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rec.ID == "" {
		t.Fatal("expected non-empty created id")
	}
	records, err := mem.ListHealthByPet(ctx, pet.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 {
		t.Fatalf("want health_records=1 got %d", len(records))
	}
	fresh, err := mem.GetPet(ctx, pet.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !fresh.Vaccinated {
		t.Fatalf("pet should be vaccinated after successful add")
	}
}
