package boardruns

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/suite"

	"github.com/makifbaysal/tasktrooper/server/internal/application/board"
	"github.com/makifbaysal/tasktrooper/server/internal/application/localrun"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

type CopiesSuite struct {
	suite.Suite
	copies *copies
	offer  localrun.Offer
	agent  uuid.UUID
}

func TestCopiesSuite(t *testing.T) { suite.Run(t, new(CopiesSuite)) }

func (s *CopiesSuite) SetupTest() {
	var err error
	s.copies, err = newCopies(s.T().TempDir())
	s.Require().NoError(err)
	s.offer = localrun.Offer{RunID: "r", TenantID: uuid.NewString(), BaseURL: "https://app.example.com/api", MemberUID: "uid"}
	s.agent = uuid.New()
}

func (s *CopiesSuite) answer(skill string) localrun.ConfigAnswer {
	root, parts, err := localrun.EncodeConfig(localrun.RunConfig{LocalConfig: board.LocalConfig{Skills: []domain.Skill{{Name: skill}}}})
	s.Require().NoError(err)
	return localrun.ConfigAnswer{Root: root, Parts: parts}
}

func (s *CopiesSuite) claim(o localrun.Offer, kind, skill string) {
	k := s.copies.open(o)
	a := s.answer(skill)
	_, err := k.take(a)
	s.Require().NoError(err)
	k.keep(kind, s.agent, uuid.New(), a)
}

func (s *CopiesSuite) whole(o localrun.Offer, skill string) bool {
	_, err := localrun.DecodeConfig(s.answer(skill).Root, s.copies.open(o).get)
	return err == nil
}

func (s *CopiesSuite) TestEveryServerCompanyAndMemberHasItsOwn() {
	s.claim(s.offer, "k", "a")
	for name, change := range map[string]func(*localrun.Offer){
		"server":  func(o *localrun.Offer) { o.BaseURL = "https://staging.example.com/api" },
		"company": func(o *localrun.Offer) { o.TenantID = uuid.NewString() },
		"member":  func(o *localrun.Offer) { o.MemberUID = "other" },
	} {
		o := s.offer
		change(&o)
		s.Empty(s.copies.open(o).have().Have, name)
	}
	o := s.offer
	o.BaseURL += "/"
	s.True(s.whole(o, "a"))
	o.MemberUID = ""
	s.Nil(s.copies.open(o))
}

func (s *CopiesSuite) TestAnAnswersPartsAreChecked() {
	a := s.answer("a")
	for h := range a.Parts {
		a.Parts[h] += " "
	}
	_, err := s.copies.open(s.offer).take(a)
	s.ErrorIs(err, localrun.ErrConfigIncomplete)
	_, err = s.copies.open(s.offer).take(localrun.ConfigAnswer{Parts: map[string]string{"../../x": "y"}})
	s.ErrorIs(err, localrun.ErrConfigIncomplete)
}

func (s *CopiesSuite) TestWhatNothingLeadsToIsDeleted() {
	s.claim(s.offer, "one", "a")
	s.claim(s.offer, "two", "b")
	s.True(s.whole(s.offer, "a"))
	s.copies.pin(s.offer, s.answer("a").Root)
	s.claim(s.offer, "one", "c")
	s.True(s.whole(s.offer, "a"), "a run still goes on under it")
	s.copies.pin(s.offer, "")
	s.claim(s.offer, "one", "c")
	s.False(s.whole(s.offer, "a"))
	s.True(s.whole(s.offer, "b"))

	k := s.copies.open(s.offer)
	old := k.roots["two"]
	old.UsedAt = time.Now().Add(-copyTTL - time.Hour)
	k.roots["two"] = old
	a := s.answer("c")
	_, _ = k.take(a)
	k.keep("one", s.agent, uuid.New(), a)
	s.False(s.whole(s.offer, "b"), "not used in a long time")
}

func (s *CopiesSuite) TestAForgottenCopyIsNotBroughtBack() {
	s.claim(s.offer, "one", "a")
	underWay := s.copies.open(s.offer)
	s.copies.forget(s.offer)
	a := s.answer("a")
	_, err := underWay.take(a)
	s.Require().NoError(err)
	underWay.keep("one", s.agent, uuid.New(), a)
	_, err = os.Stat(s.copies.dirOf(s.offer))
	s.ErrorIs(err, os.ErrNotExist)
}

func (s *CopiesSuite) TestACopyNobodyUsesExpires() {
	s.claim(s.offer, "one", "a")
	s.copies.expire()
	s.True(s.whole(s.offer, "a"))
	long := time.Now().Add(-copyTTL - time.Hour)
	s.Require().NoError(os.Chtimes(filepath.Join(s.copies.dirOf(s.offer), rootsFile), long, long))
	s.copies.pin(s.offer, s.answer("a").Root)
	s.copies.expire()
	s.True(s.whole(s.offer, "a"), "a held run goes on under it")
	s.copies.pin(s.offer, "")
	s.copies.expire()
	s.False(s.whole(s.offer, "a"))
}

func (s *CopiesSuite) TestOnlyARemovalForgets() {
	svc := &Service{copies: s.copies}
	s.claim(s.offer, "one", "a")
	svc.left(s.offer, errors.New("x"))
	svc.left(s.offer, &refusal{code: localrun.CodeGone})
	s.True(s.whole(s.offer, "a"))
	svc.left(s.offer, &refusal{code: localrun.CodeGone, removed: true})
	s.False(s.whole(s.offer, "a"))
}

func (s *CopiesSuite) TestACopyThatCannotBeWrittenIsNoError() {
	k := s.copies.open(s.offer)
	s.Require().NoError(os.WriteFile(s.copies.dirOf(s.offer), nil, 0o600))
	a := s.answer("a")
	_, err := k.take(a)
	s.NoError(err)
	k.keep("one", s.agent, uuid.New(), a)
}

func (s *CopiesSuite) TestARunGoesOnUnderItsFirstConfigurationInAWholeBundle() {
	cfg := localrun.RunConfig{LocalConfig: board.LocalConfig{Agent: domain.Agent{SystemPrompt: "then"}, Settings: board.LocalSettings{DefaultModel: "model-then"}}}
	root, parts, err := localrun.EncodeConfig(cfg)
	s.Require().NoError(err)
	k := s.copies.open(s.offer)
	_, err = k.take(localrun.ConfigAnswer{Root: root, Parts: parts})
	s.Require().NoError(err)
	svc := &Service{copies: s.copies}
	run := &localRun{held: heldRun{Offer: s.offer, Config: root}}
	for first, want := range map[string]string{root: "then", "": "now", "x": "now"} {
		claim := localrun.Claim{Bundle: &board.LocalBundle{Agent: domain.Agent{SystemPrompt: "now"}}, DefaultModel: "model-now", First: first}
		svc.goOn(run, k, &claim)
		s.Equal(want, claim.Bundle.Agent.SystemPrompt)
		s.Equal("model-"+want, claim.DefaultModel)
	}
}
