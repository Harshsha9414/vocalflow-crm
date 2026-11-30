package httpapi

import (
	"testing"

	"go.mongodb.org/mongo-driver/bson/primitive"

	"vocalflow/api/internal/models"
)

func TestPhoneticKeyConvergesAccents(t *testing.T) {
	// Same word, different accent/spelling/script -> same key.
	if phoneticKey("Shyam") != phoneticKey("श्याम") {
		t.Fatalf("shyam keys differ: %q vs %q", phoneticKey("Shyam"), phoneticKey("श्याम"))
	}
	if !phoneticClose("Sham", "Shyam") {
		t.Fatal("Sham should sound like Shyam")
	}
	if !phoneticClose("Gheeun", "Gehu") {
		t.Fatal("Gheeun should sound like Gehu")
	}
	if !phoneticClose("गेहूँ", "Gehu") {
		t.Fatal("गेहूँ should sound like Gehu")
	}
	if phoneticClose("Om", "Ram") {
		t.Fatal("short names must not fuzzy-match")
	}
	if phoneticClose("Wheat", "Gehu") {
		t.Fatal("wheat must not match gehu")
	}
}

func TestMatchCustomerListSoundsLike(t *testing.T) {
	shyam := models.Customer{ID: primitive.NewObjectID(), Name: "Shyam", NameNormalized: "shyam"}
	rakesh := models.Customer{ID: primitive.NewObjectID(), Name: "Rakesh Sharma", NameNormalized: "rakesh sharma"}
	customers := []models.Customer{shyam, rakesh}

	got, candidates := matchCustomerList(customers, "Sham")
	if got == nil || got.Name != "Shyam" || len(candidates) != 0 {
		t.Fatalf("Sham -> got=%+v candidates=%+v", got, candidates)
	}
	got, _ = matchCustomerList(customers, "श्याम")
	if got == nil || got.Name != "Shyam" {
		t.Fatalf("श्याम -> got=%+v", got)
	}
	_, candidates = matchCustomerList(customers, "Unknownpersonxyz")
	if len(candidates) != 0 {
		t.Fatalf("unknown should not match: %+v", candidates)
	}
}

func TestMatchItemPhoneticVariants(t *testing.T) {
	gehu := models.Item{ID: primitive.NewObjectID(), Name: "Gehu", NameNormalized: "gehu"}
	items := []models.Item{gehu}
	for _, heard := range []string{"Gehun", "Gheeun", "गेहूँ"} {
		got, _ := matchItem(items, heard)
		if got == nil || got.Name != "Gehu" {
			t.Fatalf("%s -> got=%+v", heard, got)
		}
	}
}
