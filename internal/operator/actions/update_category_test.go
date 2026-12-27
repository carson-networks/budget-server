package actions

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/gofrs/uuid/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/carson-networks/budget-server/internal/storage"
	"github.com/carson-networks/budget-server/internal/storage/category"
)

func TestUpdateCategory_Perform_Success(t *testing.T) {
	catID := uuid.Must(uuid.NewV4())
	newName := "Food & Groceries"
	existing := &category.Category{
		ID: catID, Name: "Food", IsParent: false, ParentCategoryID: nil,
		IsDisabled: false, CategoryType: category.CatergoryType_Expense,
	}

	mockCat := &storage.MockICategoryWriter{}
	mockCat.EXPECT().
		GetByID(mock.Anything, catID).
		Return(existing, nil)
	mockCat.EXPECT().
		Update(mock.Anything, catID, mock.MatchedBy(func(u *category.CategoryUpdate) bool {
			return u != nil && u.Name != nil && *u.Name == newName
		})).
		Return(nil)

	wt := storage.NewWriterForTest()
	wt.Category = mockCat
	action := &UpdateCategory{
		ID:   catID,
		Name: &newName,
	}

	err := action.Perform(context.Background(), wt)
	require.NoError(t, err)
	mockCat.AssertExpectations(t)
}

func TestUpdateCategory_Perform_Success_WithNewParent(t *testing.T) {
	catID := uuid.Must(uuid.NewV4())
	parentID := uuid.Must(uuid.NewV4())
	existing := &category.Category{
		ID: catID, Name: "Food", IsParent: false, ParentCategoryID: nil,
		IsDisabled: false, CategoryType: category.CatergoryType_Expense,
	}
	parent := &category.Category{
		ID: parentID, Name: "Expenses", IsParent: true, ParentCategoryID: nil,
		IsDisabled: false, CategoryType: category.CatergoryType_Expense,
	}

	mockCat := &storage.MockICategoryWriter{}
	mockCat.EXPECT().
		GetByID(mock.Anything, catID).
		Return(existing, nil)
	mockCat.EXPECT().
		List(mock.Anything, mock.MatchedBy(func(f *category.CategoryFilter) bool {
			return f != nil && f.Limit == 1 && f.ParentID != nil && *f.ParentID == catID
		})).
		Return(&category.CategoryListResult{}, nil)
	mockCat.EXPECT().
		GetByID(mock.Anything, parentID).
		Return(parent, nil)
	mockCat.EXPECT().
		Update(mock.Anything, catID, mock.MatchedBy(func(u *category.CategoryUpdate) bool {
			return u != nil && u.ParentCategoryID != nil && *u.ParentCategoryID == parentID
		})).
		Return(nil)

	wt := storage.NewWriterForTest()
	wt.Category = mockCat
	action := &UpdateCategory{
		ID:               catID,
		ParentCategoryID: &parentID,
	}

	err := action.Perform(context.Background(), wt)
	require.NoError(t, err)
	mockCat.AssertExpectations(t)
}

func TestUpdateCategory_Perform_CategoryNotFound(t *testing.T) {
	catID := uuid.Must(uuid.NewV4())
	mockCat := &storage.MockICategoryWriter{}
	mockCat.EXPECT().
		GetByID(mock.Anything, catID).
		Return(nil, sql.ErrNoRows)

	wt := storage.NewWriterForTest()
	wt.Category = mockCat
	newName := "Updated"
	action := &UpdateCategory{
		ID:   catID,
		Name: &newName,
	}

	err := action.Perform(context.Background(), wt)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrCategoryNotFound)
	mockCat.AssertExpectations(t)
}

func TestUpdateCategory_Perform_ParentNotFound(t *testing.T) {
	catID := uuid.Must(uuid.NewV4())
	parentID := uuid.Must(uuid.NewV4())
	existing := &category.Category{
		ID: catID, Name: "Food", IsParent: false, ParentCategoryID: nil,
		IsDisabled: false, CategoryType: category.CatergoryType_Expense,
	}

	mockCat := &storage.MockICategoryWriter{}
	mockCat.EXPECT().
		GetByID(mock.Anything, catID).
		Return(existing, nil)
	mockCat.EXPECT().
		List(mock.Anything, mock.MatchedBy(func(f *category.CategoryFilter) bool {
			return f != nil && f.Limit == 1 && f.ParentID != nil && *f.ParentID == catID
		})).
		Return(&category.CategoryListResult{}, nil)
	mockCat.EXPECT().
		GetByID(mock.Anything, parentID).
		Return(nil, sql.ErrNoRows)

	wt := storage.NewWriterForTest()
	wt.Category = mockCat
	action := &UpdateCategory{
		ID:               catID,
		ParentCategoryID: &parentID,
	}

	err := action.Perform(context.Background(), wt)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrParentCategoryNotFound)
	mockCat.AssertExpectations(t)
}

func TestUpdateCategory_Perform_ParentNotAGroup(t *testing.T) {
	catID := uuid.Must(uuid.NewV4())
	parentID := uuid.Must(uuid.NewV4())
	existing := &category.Category{
		ID: catID, Name: "Food", IsParent: false, ParentCategoryID: nil,
		IsDisabled: false, CategoryType: category.CatergoryType_Expense,
	}
	parent := &category.Category{
		ID: parentID, Name: "Leaf", IsParent: false, ParentCategoryID: nil,
		IsDisabled: false, CategoryType: category.CatergoryType_Expense,
	}

	mockCat := &storage.MockICategoryWriter{}
	mockCat.EXPECT().
		GetByID(mock.Anything, catID).
		Return(existing, nil)
	mockCat.EXPECT().
		List(mock.Anything, mock.MatchedBy(func(f *category.CategoryFilter) bool {
			return f != nil && f.Limit == 1 && f.ParentID != nil && *f.ParentID == catID
		})).
		Return(&category.CategoryListResult{}, nil)
	mockCat.EXPECT().
		GetByID(mock.Anything, parentID).
		Return(parent, nil)

	wt := storage.NewWriterForTest()
	wt.Category = mockCat
	action := &UpdateCategory{
		ID:               catID,
		ParentCategoryID: &parentID,
	}

	err := action.Perform(context.Background(), wt)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrSpecifiedCategoryParentIsNotParent)
	mockCat.AssertExpectations(t)
}

func TestUpdateCategory_Perform_UpdateError(t *testing.T) {
	catID := uuid.Must(uuid.NewV4())
	updateErr := errors.New("update failed")
	existing := &category.Category{
		ID: catID, Name: "Food", IsParent: false, ParentCategoryID: nil,
		IsDisabled: false, CategoryType: category.CatergoryType_Expense,
	}

	mockCat := &storage.MockICategoryWriter{}
	mockCat.EXPECT().
		GetByID(mock.Anything, catID).
		Return(existing, nil)
	mockCat.EXPECT().
		Update(mock.Anything, catID, mock.Anything).
		Return(updateErr)

	wt := storage.NewWriterForTest()
	wt.Category = mockCat
	newName := "Updated"
	action := &UpdateCategory{
		ID:   catID,
		Name: &newName,
	}

	err := action.Perform(context.Background(), wt)
	assert.ErrorIs(t, err, updateErr)
	mockCat.AssertExpectations(t)
}

func TestUpdateCategory_Perform_RejectsParentWhenCategoryHasChildren(t *testing.T) {
	catID := uuid.Must(uuid.NewV4())
	parentID := uuid.Must(uuid.NewV4())
	childID := uuid.Must(uuid.NewV4())
	existing := &category.Category{
		ID: catID, Name: "Food", IsParent: true, ParentCategoryID: nil,
		IsDisabled: false, CategoryType: category.CatergoryType_Expense,
	}

	mockCat := &storage.MockICategoryWriter{}
	mockCat.EXPECT().
		GetByID(mock.Anything, catID).
		Return(existing, nil)
	mockCat.EXPECT().
		List(mock.Anything, mock.MatchedBy(func(f *category.CategoryFilter) bool {
			return f != nil && f.Limit == 1 && f.ParentID != nil && *f.ParentID == catID
		})).
		Return(&category.CategoryListResult{
			Categories: []*category.Category{{ID: childID, Name: "Groceries", ParentCategoryID: &catID}},
		}, nil)

	wt := storage.NewWriterForTest()
	wt.Category = mockCat
	action := &UpdateCategory{
		ID:               catID,
		ParentCategoryID: &parentID,
	}

	err := action.Perform(context.Background(), wt)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrCategoryWithChildrenCannotHaveParent)
	mockCat.AssertExpectations(t)
}

func TestUpdateCategory_Perform_AllowsUnchangedParentWhenCategoryHasChildren(t *testing.T) {
	catID := uuid.Must(uuid.NewV4())
	parentID := uuid.Must(uuid.NewV4())
	newName := "Food & Dining"
	existing := &category.Category{
		ID: catID, Name: "Food", IsParent: true, ParentCategoryID: &parentID,
		IsDisabled: false, CategoryType: category.CatergoryType_Expense,
	}

	mockCat := &storage.MockICategoryWriter{}
	mockCat.EXPECT().
		GetByID(mock.Anything, catID).
		Return(existing, nil)
	mockCat.EXPECT().
		Update(mock.Anything, catID, mock.MatchedBy(func(u *category.CategoryUpdate) bool {
			return u != nil && u.Name != nil && *u.Name == newName
		})).
		Return(nil)

	wt := storage.NewWriterForTest()
	wt.Category = mockCat
	action := &UpdateCategory{
		ID:               catID,
		Name:             &newName,
		ParentCategoryID: &parentID,
	}

	err := action.Perform(context.Background(), wt)
	require.NoError(t, err)
	mockCat.AssertExpectations(t)
}
