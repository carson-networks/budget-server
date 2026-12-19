package operator

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/carson-networks/budget-server/internal/operator/actions"
	"github.com/carson-networks/budget-server/internal/storage"
)

func TestOperator_processItem_Success(t *testing.T) {
	ctx := context.Background()
	mockStorage := &MockIStorage{}
	mockAction := &actions.MockIAction{}

	tx := &mockTx{}
	wt := storage.NewWriterForTestWithTx(tx)

	mockStorage.EXPECT().
		Write(mock.Anything).
		Return(wt, nil)
	mockAction.EXPECT().
		Perform(mock.Anything, wt).
		Return(nil)

	queue := make(chan ActionItem, 1)
	op := NewOperator(mockStorage, queue)

	respCh := make(chan ActionItemResponse, 1)
	queue <- ActionItem{ctx: ctx, action: mockAction, response: respCh}
	close(queue)

	op.Run()

	resp := <-respCh
	require.NoError(t, resp.err)
	assert.True(t, tx.commitCalled, "Commit should have been called")
	assert.False(t, tx.rollbackCalled, "Rollback should not have been called")
	mockStorage.AssertExpectations(t)
	mockAction.AssertExpectations(t)
}

func TestOperator_processItem_WriteFails(t *testing.T) {
	ctx := context.Background()
	writeErr := errors.New("write failed")
	mockStorage := &MockIStorage{}
	mockAction := &actions.MockIAction{}

	mockStorage.EXPECT().
		Write(mock.Anything).
		Return(nil, writeErr)

	queue := make(chan ActionItem, 1)
	op := NewOperator(mockStorage, queue)

	respCh := make(chan ActionItemResponse, 1)
	queue <- ActionItem{ctx: ctx, action: mockAction, response: respCh}
	close(queue)

	op.Run()

	resp := <-respCh
	assert.ErrorIs(t, resp.err, writeErr)
	mockStorage.AssertExpectations(t)
	mockAction.AssertNotCalled(t, "Perform")
}

func TestOperator_processItem_PerformFails(t *testing.T) {
	ctx := context.Background()
	performErr := errors.New("perform failed")
	mockStorage := &MockIStorage{}
	mockAction := &actions.MockIAction{}

	tx := &mockTx{}
	wt := storage.NewWriterForTestWithTx(tx)

	mockStorage.EXPECT().
		Write(mock.Anything).
		Return(wt, nil)
	mockAction.EXPECT().
		Perform(mock.Anything, wt).
		Return(performErr)

	queue := make(chan ActionItem, 1)
	op := NewOperator(mockStorage, queue)

	respCh := make(chan ActionItemResponse, 1)
	queue <- ActionItem{ctx: ctx, action: mockAction, response: respCh}
	close(queue)

	op.Run()

	resp := <-respCh
	assert.ErrorIs(t, resp.err, performErr)
	assert.False(t, tx.commitCalled, "Commit should not have been called")
	assert.True(t, tx.rollbackCalled, "Rollback should have been called")
	mockStorage.AssertExpectations(t)
	mockAction.AssertExpectations(t)
}

func TestOperator_processItem_CommitFails(t *testing.T) {
	ctx := context.Background()
	commitErr := errors.New("commit failed")
	mockStorage := &MockIStorage{}
	mockAction := &actions.MockIAction{}

	tx := &mockTx{commitErr: commitErr}
	wt := storage.NewWriterForTestWithTx(tx)

	mockStorage.EXPECT().
		Write(mock.Anything).
		Return(wt, nil)
	mockAction.EXPECT().
		Perform(mock.Anything, wt).
		Return(nil)

	queue := make(chan ActionItem, 1)
	op := NewOperator(mockStorage, queue)

	respCh := make(chan ActionItemResponse, 1)
	queue <- ActionItem{ctx: ctx, action: mockAction, response: respCh}
	close(queue)

	op.Run()

	resp := <-respCh
	assert.ErrorIs(t, resp.err, commitErr)
	assert.True(t, tx.commitCalled, "Commit should have been called")
	mockStorage.AssertExpectations(t)
	mockAction.AssertExpectations(t)
}

func TestOperator_Run_ExitsOnClosedChannel(t *testing.T) {
	mockStorage := &MockIStorage{}
	queue := make(chan ActionItem)
	op := NewOperator(mockStorage, queue)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		op.Run()
	}()

	close(queue)
	wg.Wait()
}

type recordingTx struct {
	commitErr      error
	commitCalled   bool
	rollbackCalled bool
	onCommit       func()
}

func (r *recordingTx) Commit(ctx context.Context) error {
	r.commitCalled = true
	if r.onCommit != nil {
		r.onCommit()
	}
	return r.commitErr
}

func (r *recordingTx) Rollback(ctx context.Context) error {
	r.rollbackCalled = true
	return nil
}

type recordingPostCommitAction struct {
	performErr        error
	onPerform         func()
	onAfterCommit     func()
	afterCommitCalled bool
}

func (a *recordingPostCommitAction) Perform(ctx context.Context, writer *storage.Writer) error {
	if a.onPerform != nil {
		a.onPerform()
	}
	return a.performErr
}

func (a *recordingPostCommitAction) AfterCommit() {
	a.afterCommitCalled = true
	if a.onAfterCommit != nil {
		a.onAfterCommit()
	}
}

func TestOperator_processItem_PostCommitRunsAfterCommit(t *testing.T) {
	ctx := context.Background()
	mockStorage := &MockIStorage{}

	var order []string
	tx := &recordingTx{
		onCommit: func() { order = append(order, "commit") },
	}
	wt := storage.NewWriterForTestWithTx(tx)
	action := &recordingPostCommitAction{
		onPerform:     func() { order = append(order, "perform") },
		onAfterCommit: func() { order = append(order, "after_commit") },
	}

	mockStorage.EXPECT().
		Write(mock.Anything).
		Return(wt, nil)

	queue := make(chan ActionItem, 1)
	op := NewOperator(mockStorage, queue)

	respCh := make(chan ActionItemResponse, 1)
	queue <- ActionItem{ctx: ctx, action: action, response: respCh}
	close(queue)

	op.Run()

	resp := <-respCh
	require.NoError(t, resp.err)
	assert.True(t, tx.commitCalled)
	assert.False(t, tx.rollbackCalled)
	assert.True(t, action.afterCommitCalled)
	assert.Equal(t, []string{"perform", "commit", "after_commit"}, order)
	mockStorage.AssertExpectations(t)
}

func TestOperator_processItem_PostCommitSkippedOnPerformError(t *testing.T) {
	ctx := context.Background()
	performErr := errors.New("perform failed")
	mockStorage := &MockIStorage{}

	tx := &recordingTx{}
	wt := storage.NewWriterForTestWithTx(tx)
	action := &recordingPostCommitAction{performErr: performErr}

	mockStorage.EXPECT().
		Write(mock.Anything).
		Return(wt, nil)

	queue := make(chan ActionItem, 1)
	op := NewOperator(mockStorage, queue)

	respCh := make(chan ActionItemResponse, 1)
	queue <- ActionItem{ctx: ctx, action: action, response: respCh}
	close(queue)

	op.Run()

	resp := <-respCh
	assert.ErrorIs(t, resp.err, performErr)
	assert.False(t, tx.commitCalled)
	assert.True(t, tx.rollbackCalled)
	assert.False(t, action.afterCommitCalled)
	mockStorage.AssertExpectations(t)
}

func TestOperator_processItem_PostCommitSkippedOnCommitError(t *testing.T) {
	ctx := context.Background()
	commitErr := errors.New("commit failed")
	mockStorage := &MockIStorage{}

	tx := &recordingTx{commitErr: commitErr}
	wt := storage.NewWriterForTestWithTx(tx)
	action := &recordingPostCommitAction{}

	mockStorage.EXPECT().
		Write(mock.Anything).
		Return(wt, nil)

	queue := make(chan ActionItem, 1)
	op := NewOperator(mockStorage, queue)

	respCh := make(chan ActionItemResponse, 1)
	queue <- ActionItem{ctx: ctx, action: action, response: respCh}
	close(queue)

	op.Run()

	resp := <-respCh
	assert.ErrorIs(t, resp.err, commitErr)
	assert.True(t, tx.commitCalled)
	assert.False(t, action.afterCommitCalled)
	mockStorage.AssertExpectations(t)
}
