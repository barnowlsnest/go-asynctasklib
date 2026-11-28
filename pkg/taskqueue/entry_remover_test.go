package taskqueue

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/suite"
)

var errDiedAgain = errors.New("died again")

type testDyingBackend struct {
	Backend
	afterEnqueue func(Task)
}

func (b *testDyingBackend) Enqueue(ctx context.Context, task Task) error {
	if err := b.Backend.Enqueue(ctx, task); err != nil {
		return err
	}
	b.afterEnqueue(task)
	return nil
}

type testIDOnlyDeadLetter struct {
	DeadLetter
}

type EntryRemoverSuite struct {
	suite.Suite
	ctx context.Context
}

func (s *EntryRemoverSuite) SetupTest() { s.ctx = context.Background() }

func TestEntryRemoverSuite(t *testing.T) {
	suite.Run(t, new(EntryRemoverSuite))
}

func (s *EntryRemoverSuite) TestRedriveWhenTaskDiesAgainBeforeRemoval() {
	cases := []struct {
		name         string
		store        func(*MemoryDeadLetter) DeadLetter
		expectedDead int
	}{
		{
			name:         "store with RemoveEntry keeps the newer entry",
			store:        func(memory *MemoryDeadLetter) DeadLetter { return memory },
			expectedDead: 1,
		},
		{
			name:         "store without RemoveEntry falls back to Remove by ID",
			store:        func(memory *MemoryDeadLetter) DeadLetter { return testIDOnlyDeadLetter{DeadLetter: memory} },
			expectedDead: 0,
		},
	}

	for _, tc := range cases {
		s.Run(tc.name, func() {
			const taskID = uint64(9)
			memory := NewMemoryDeadLetter()
			backend := &testDyingBackend{Backend: NewMemoryBackend(ModePriority)}
			backend.afterEnqueue = func(task Task) { s.Require().NoError(memory.Add(s.ctx, task, errDiedAgain)) }
			queue := newTestQueue(&s.Suite, s.ctx, WithBackend(backend), WithDeadLetter(tc.store(memory)))
			defer func() { s.Require().NoError(queue.Close(s.ctx)) }()

			s.Require().NoError(memory.Add(s.ctx, &fakeTask{id: taskID, seq: 1}, errDead))
			s.Require().NoError(queue.Redrive(s.ctx, taskID))

			listed, err := memory.List(s.ctx, 0)
			s.Require().NoError(err)
			s.Require().Len(listed, tc.expectedDead)
			if tc.expectedDead > 0 {
				s.ErrorIs(listed[0].Reason, errDiedAgain)
			}
		})
	}
}
