package testutil

import (
	"testing"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/repo"
)

func testReferences(t *testing.T, newStore func(*testing.T) repo.Store) {
	t.Run("CRUDAndIsolation", func(t *testing.T) {
		st := newStore(t)
		ws := bootstrap(t, st, "ref", at(0))
		other := bootstrap(t, st, "other", at(0))

		r1 := &domain.Reference{
			ID: uid(), SpaceID: ws.space.ID, Key: "Smith2024", Type: domain.ReferenceTypeArticle,
			Title: "Attention Is All You Need", Authors: []domain.ReferenceAuthor{{Family: "Smith", Given: "John"}},
			Editors: []domain.ReferenceAuthor{{Family: "Doe", Given: "Jane"}}, Year: "2024",
			ContainerTitle: "Journal of AI", Volume: "12", Issue: "3", Pages: "1--10",
			DOI: "10.1000/xyz", URL: "https://example.com/p", ISBN: "978-0-00-000000-0",
			CreatedBy: ws.user.ID, CreatedAt: at(1), UpdatedAt: at(1),
		}
		must(t, st.CreateReference(ctx(), r1))

		got, err := st.GetReference(ctx(), ws.space.ID, r1.ID)
		must(t, err)
		if got.Key != "Smith2024" || got.Type != domain.ReferenceTypeArticle || len(got.Authors) != 1 || got.Authors[0].Family != "Smith" {
			t.Fatalf("unexpected reference: %+v", got)
		}
		got.Editors[0].Family = "Mutated"
		got2, err := st.GetReferenceByKey(ctx(), ws.space.ID, "smith2024")
		must(t, err)
		if got2.Editors[0].Family != "Doe" {
			t.Fatalf("store returned aliased editors slice: %+v", got2.Editors)
		}

		// Duplicate key (case-insensitive) and duplicate id conflict.
		dup := *r1
		dup.ID = uid()
		dup.Key = "smith2024"
		mustErr(t, st.CreateReference(ctx(), &dup), domain.ErrConflict)
		dup = *r1
		mustErr(t, st.CreateReference(ctx(), &dup), domain.ErrConflict)

		// Same key in another space is allowed.
		otherRef := *r1
		otherRef.ID = uid()
		otherRef.SpaceID = other.space.ID
		otherRef.CreatedBy = other.user.ID
		must(t, st.CreateReference(ctx(), &otherRef))

		// Cross-space read/update/delete is not found.
		_, err = st.GetReference(ctx(), other.space.ID, r1.ID)
		mustErr(t, err, domain.ErrNotFound)
		_, err = st.GetReferenceByKey(ctx(), other.space.ID, "Smith2024")
		// Same key exists in other space (own ref), so it resolves to otherRef.
		must(t, err)
		foreign := *r1
		foreign.SpaceID = other.space.ID
		foreign.Title = "hijack"
		mustErr(t, st.UpdateReference(ctx(), &foreign), domain.ErrNotFound)
		mustErr(t, st.DeleteReference(ctx(), other.space.ID, r1.ID), domain.ErrNotFound)

		// Update fields + key uniqueness.
		r1.Title = "Updated Title"
		r1.Year = "2025"
		r1.UpdatedAt = at(5)
		must(t, st.UpdateReference(ctx(), r1))
		got, err = st.GetReference(ctx(), ws.space.ID, r1.ID)
		must(t, err)
		if got.Title != "Updated Title" || got.Year != "2025" || !got.UpdatedAt.Equal(at(5)) {
			t.Fatalf("update not persisted: %+v", got)
		}
		second := &domain.Reference{ID: uid(), SpaceID: ws.space.ID, Key: "Lee2023", Type: domain.ReferenceTypeBook, Title: "Book", CreatedBy: ws.user.ID, CreatedAt: at(2), UpdatedAt: at(2)}
		must(t, st.CreateReference(ctx(), second))
		second.Key = "smith2024"
		mustErr(t, st.UpdateReference(ctx(), second), domain.ErrConflict)
		// Failed update must not mutate stored value.
		gotSecond, err := st.GetReference(ctx(), ws.space.ID, second.ID)
		must(t, err)
		if gotSecond.Key != "Lee2023" {
			t.Fatalf("failed update mutated key: %+v", gotSecond)
		}

		must(t, st.DeleteReference(ctx(), ws.space.ID, r1.ID))
		_, err = st.GetReference(ctx(), ws.space.ID, r1.ID)
		mustErr(t, err, domain.ErrNotFound)
		mustErr(t, st.DeleteReference(ctx(), ws.space.ID, r1.ID), domain.ErrNotFound)
	})

	t.Run("ListSearchPagination", func(t *testing.T) {
		st := newStore(t)
		ws := bootstrap(t, st, "reflist", at(0))
		refs := []*domain.Reference{
			{ID: uid(), SpaceID: ws.space.ID, Key: "alpha2020", Type: domain.ReferenceTypeArticle, Title: "Graph Learning", Authors: []domain.ReferenceAuthor{{Family: "Zhang", Given: "Wei"}}, Year: "2020", ContainerTitle: "Nature", CreatedBy: ws.user.ID, CreatedAt: at(1), UpdatedAt: at(1)},
			{ID: uid(), SpaceID: ws.space.ID, Key: "beta2021", Type: domain.ReferenceTypeBook, Title: "Deep Models", Authors: []domain.ReferenceAuthor{{Family: "Li", Given: "Na"}}, Year: "2021", Publisher: "Press", CreatedBy: ws.user.ID, CreatedAt: at(2), UpdatedAt: at(2)},
			{ID: uid(), SpaceID: ws.space.ID, Key: "gamma2022", Type: domain.ReferenceTypeReport, Title: "Annual Report", Authors: []domain.ReferenceAuthor{{Literal: "WHO"}}, Year: "2022", CreatedBy: ws.user.ID, CreatedAt: at(3), UpdatedAt: at(3)},
		}
		for _, r := range refs {
			must(t, st.CreateReference(ctx(), r))
		}
		items, total, err := st.ListReferences(ctx(), ws.space.ID, "", 0, 0)
		must(t, err)
		if total != 3 || len(items) != 3 || items[0].Key != "gamma2022" || items[2].Key != "alpha2020" {
			t.Fatalf("unexpected full list: total=%d items=%+v", total, items)
		}
		page1, total, err := st.ListReferences(ctx(), ws.space.ID, "", 2, 0)
		must(t, err)
		if total != 3 || len(page1) != 2 || page1[0].Key != "gamma2022" || page1[1].Key != "beta2021" {
			t.Fatalf("unexpected page1: total=%d items=%+v", total, page1)
		}
		page2, _, err := st.ListReferences(ctx(), ws.space.ID, "", 2, 2)
		must(t, err)
		if len(page2) != 1 || page2[0].Key != "alpha2020" {
			t.Fatalf("unexpected page2: %+v", page2)
		}
		// Search by author, title, year, key; case-insensitive.
		cases := []struct {
			q    string
			want int
		}{
			{"graph", 1}, {"zhang", 1}, {"2021", 1}, {"GAMMA", 1}, {"202", 3}, {"nobody", 0},
		}
		for _, tc := range cases {
			got, n, err := st.ListReferences(ctx(), ws.space.ID, tc.q, 0, 0)
			must(t, err)
			if n != tc.want || len(got) != tc.want {
				t.Fatalf("q=%q: got total=%d len=%d, want %d", tc.q, n, len(got), tc.want)
			}
		}
	})
}
