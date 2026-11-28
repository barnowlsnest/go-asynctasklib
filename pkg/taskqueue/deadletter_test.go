package taskqueue

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
)

var errDead = errors.New("boom")

type MemoryDeadLetterSuite struct {
	suite.Suite
	ctx context.Context
}

func (s *MemoryDeadLetterSuite) SetupTest() { s.ctx = context.Background() }

func TestMemoryDeadLetterSuite(t *testing.T) {
	suite.Run(t, new(MemoryDeadLetterSuite))
}

func (s *MemoryDeadLetterSuite) TestAddListRemoveLen() {
	const taskID = uint64(7)
	dlq := NewMemoryDeadLetter()

	s.Require().NoError(dlq.Add(s.ctx, &fakeTask{id: taskID, seq: 1}, errDead))

	length, err := dlq.Len(s.ctx)
	s.Require().NoError(err)
	s.Equal(1, length)

	listed, err := dlq.List(s.ctx, 10)
	s.Require().NoError(err)
	s.Require().Len(listed, 1)
	s.Equal(taskID, listed[0].Task.ID())
	s.ErrorIs(listed[0].Reason, errDead)

	s.Require().NoError(dlq.Remove(s.ctx, taskID))
	length, err = dlq.Len(s.ctx)
	s.Require().NoError(err)
	s.Zero(length)
}

func (s *MemoryDeadLetterSuite) TestListRespectsLimit() {
	dlq := NewMemoryDeadLetter()
	const total = 5
	for id := uint64(1); id <= total; id++ {
		s.Require().NoError(dlq.Add(s.ctx, &fakeTask{id: id, seq: id}, errDead))
	}

	const limit = 2
	listed, err := dlq.List(s.ctx, limit)
	s.Require().NoError(err)
	s.Len(listed, limit)
}

func (s *MemoryDeadLetterSuite) TestAddNilTask() {
	dlq := NewMemoryDeadLetter()
	s.ErrorIs(dlq.Add(s.ctx, nil, errDead), ErrTaskNil)
}

func (s *MemoryDeadLetterSuite) TestRemoveEntry() {
	const taskID = uint64(7)
	cases := []struct {
		name        string
		newerDeath  bool
		expectedLen int
	}{
		{name: "listed entry is removed", newerDeath: false, expectedLen: 0},
		{name: "newer entry for the same ID is kept", newerDeath: true, expectedLen: 1},
	}

	for _, tc := range cases {
		s.Run(tc.name, func() {
			dlq := NewMemoryDeadLetter()
			s.Require().NoError(dlq.Add(s.ctx, &fakeTask{id: taskID, seq: 1}, errDead))
			listed, err := dlq.List(s.ctx, 0)
			s.Require().NoError(err)
			s.Require().Len(listed, 1)
			if tc.newerDeath {
				s.Require().NoError(dlq.Add(s.ctx, &fakeTask{id: taskID, seq: 1}, errDead))
			}

			s.Require().NoError(dlq.RemoveEntry(s.ctx, listed[0]))

			length, err := dlq.Len(s.ctx)
			s.Require().NoError(err)
			s.Equal(tc.expectedLen, length)
		})
	}
}

func (s *MemoryDeadLetterSuite) TestRemoveEntryRejectsNilTaskAndCanceledContext() {
	dlq := NewMemoryDeadLetter()
	s.ErrorIs(dlq.RemoveEntry(s.ctx, DeadTask{}), ErrTaskNil)

	ctx, cancel := context.WithCancel(s.ctx)
	cancel()
	s.ErrorIs(dlq.RemoveEntry(ctx, DeadTask{Task: &fakeTask{id: 1, seq: 1}}), context.Canceled)
}

func (s *MemoryDeadLetterSuite) TestAddKeepsDeadAtStrictlyLaterForSameID() {
	const (
		taskID     = uint64(7)
		frozenUnix = int64(1_700_000_000)
	)
	frozen := time.Unix(frozenUnix, 0)
	dlq := NewMemoryDeadLetter()
	dlq.now = func() time.Time { return frozen }

	s.Require().NoError(dlq.Add(s.ctx, &fakeTask{id: taskID, seq: 1}, errDead))
	first, err := dlq.List(s.ctx, 0)
	s.Require().NoError(err)
	s.Require().Len(first, 1)

	s.Require().NoError(dlq.Add(s.ctx, &fakeTask{id: taskID, seq: 1}, errDead))
	second, err := dlq.List(s.ctx, 0)
	s.Require().NoError(err)
	s.Require().Len(second, 1)

	s.True(second[0].DeadAt.After(first[0].DeadAt), "a newer death must get a later DeadAt even when the clock has not moved")
}
