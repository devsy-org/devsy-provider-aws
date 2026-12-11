package aws

import (
	"errors"
	"time"

	"github.com/aws/smithy-go"
	"github.com/devsy-org/devsy/pkg/log"
)

// SSM tunnel failures come from the local AWS CLI process, not from API errors,
// so callers on the tunnel path need these values directly.
const (
	ErrorCodeSSMUnreachable   = "aws_ssm_unreachable"
	RemediationSSMUnreachable = "Check the instance SSM agent, permissions, and network access."
)

func awsErrorCode(err error) (string, string) {
	var apiErr smithy.APIError
	if !errors.As(err, &apiErr) {
		return "", ""
	}
	switch apiErr.ErrorCode() {
	case "ExpiredToken", "ExpiredTokenException", "RequestExpired":
		return "aws_credentials_expired", "Refresh AWS credentials and retry."
	case "InstanceLimitExceeded",
		"VcpuLimitExceeded",
		"ResourceLimitExceeded",
		"LimitExceeded",
		"LimitExceededException":
		return "aws_quota_exceeded", "Check AWS service quotas and request an increase."
	case "InvalidSubnetID.NotFound", "InvalidSubnet.Conflict", "InvalidSubnet.Range":
		return "aws_subnet_misconfigured", "Check the configured subnet and region."
	case "TargetNotConnected":
		return ErrorCodeSSMUnreachable, RemediationSSMUnreachable
	default:
		return "", ""
	}
}

type awsStep struct {
	operation  string
	machineID  string
	instanceID string
	started    time.Time
}

func logAWSStep(step awsStep, err error) {
	if err == nil && !log.DebugEnabled() {
		return
	}
	fields := []any{
		"component", "provider",
		"provider", "aws",
		"aws_step", step.operation,
		"duration_ms", time.Since(step.started).Milliseconds(),
	}
	if step.machineID != "" {
		fields = append(fields, "machine_id", step.machineID)
	}
	if step.instanceID != "" {
		fields = append(fields, "instance_id", step.instanceID)
	}
	if err != nil {
		if code, remediation := awsErrorCode(err); code != "" {
			fields = append(fields, "error_code", code, "remediation", remediation)
		}
		log.Errorw("AWS operation failed", fields...)
		return
	}
	log.Debugw("AWS operation completed", fields...)
}
