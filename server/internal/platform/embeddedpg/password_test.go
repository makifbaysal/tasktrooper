package embeddedpg

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/suite"
)

type PasswordSuite struct {
	StartParametersSuite
}

func TestPasswordSuite(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping embedded postgres integration test in short mode")
	}
	if runtime.GOOS == "windows" {
		t.Skip("the cluster keeps its default password on windows")
	}
	suite.Run(t, new(PasswordSuite))
}

func (s *PasswordSuite) TestAClusterInitialisedOnStockSettingsPicksThemUpOnItsNextStart() {
	s.T().Skip("covered by StartParametersSuite")
}

func (s *PasswordSuite) TestARunningClusterRefusesTheDefaultPasswordAndAStoppedOneHasItBack() {
	ctx := context.Background()
	binaries, pgData := filepath.Join(s.dir, "bin"), filepath.Join(s.dir, "postgres")
	port, err := freePort()
	s.Require().NoError(err)
	old := s.start(s.config(port))
	s.True(accepts(ctx, port, password))
	s.Require().NoError(old.Stop())

	pass := sessionPassword(ctx, binaries, pgData, false, true)
	s.Require().NotEqual(password, pass)
	port, err = freePort()
	s.Require().NoError(err)
	running := s.start(s.config(port).Password(pass))
	s.False(accepts(ctx, port, password), "a program on this machine could open the database with the published password")
	s.True(accepts(ctx, port, pass))
	restorePassword(port, pass)
	s.Require().NoError(running.Stop())

	port, err = freePort()
	s.Require().NoError(err)
	downgraded := s.start(s.config(port))
	s.True(accepts(ctx, port, password))
	s.Require().NoError(downgraded.Stop())

	lost := sessionPassword(ctx, binaries, pgData, false, true)
	s.Require().NotEqual(password, lost)
	again := sessionPassword(ctx, binaries, pgData, false, true)
	s.NotEqual(lost, again)
	port, err = freePort()
	s.Require().NoError(err)
	afterCrash := s.start(s.config(port).Password(again))
	s.Require().NoError(afterCrash.Stop())
}

func (s *PasswordSuite) TestABackendThatCannotSetThePasswordLeavesTheDefaultOne() {
	s.Require().NoError(os.MkdirAll(filepath.Join(s.dir, "bin"), 0o755))

	s.Equal(password, sessionPassword(context.Background(), s.dir, filepath.Join(s.dir, "postgres"), false, true))
	s.Equal(password, sessionPassword(context.Background(), s.dir, filepath.Join(s.dir, "postgres"), false, false))
}

func (s *PasswordSuite) TestASecondServerDoesNotTakeOverADataDirectoryInUse() {
	wait := lockWait
	lockWait = 0
	defer func() { lockWait = wait }()
	unlock, err := lockCluster(s.dir)
	s.Require().NoError(err)

	_, err = lockCluster(s.dir)
	s.ErrorContains(err, "another TaskTrooper server is running")

	unlock()
	release, err := lockCluster(s.dir)
	s.Require().NoError(err)
	release()
}
