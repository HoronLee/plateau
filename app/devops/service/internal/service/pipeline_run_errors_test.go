package service_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	"github.com/HoronLee/plateau/app/devops/service/internal/service"
	kerrors "github.com/go-kratos/kratos/v3/errors"
	"github.com/stretchr/testify/require"
)

type failedPipelineRunRead struct {
	biz.PipelineRunRepo
	err error
}

func (f *failedPipelineRunRead) GetPipelineRun(context.Context, devopsv1.PipelineRunName) (*devopsv1.PipelineRun, error) {
	return nil, f.err
}

func TestPipelineRunOwnershipConflictAndSanitizedArchiveFailure(t *testing.T) {
	read := &failedPipelineRunRead{}
	uc, err := biz.NewPipelineRunUsecase(read)
	require.NoError(t, err)
	svc, err := service.NewPipelineRunService(uc)
	require.NoError(t, err)
	request := &devopsv1.GetPipelineRunRequest{Name: devopsv1.NewPipelineRunName("01a2643d-51fe-7d22-b818-23bddb9903a8", "build").MustFormat()}
	read.err = errors.Join(biz.ErrConflict, errors.New("foreign namespace"))
	_, err = svc.GetPipelineRun(t.Context(), request)
	require.Equal(t, http.StatusConflict, kerrors.Code(err))
	require.True(t, devopsv1.IsPipelineRunErrorReasonConflict(err))
	require.NotContains(t, kerrors.FromError(err).Message, "foreign namespace")
	read.err = errors.Join(biz.ErrResultsUnavailable, errors.New("untrusted upstream response"))
	_, err = svc.GetPipelineRun(t.Context(), request)
	require.True(t, devopsv1.IsPipelineRunErrorReasonResultsUnavailable(err))
	require.NotContains(t, kerrors.FromError(err).Message, "untrusted upstream response")
}
