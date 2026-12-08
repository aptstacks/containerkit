package containerkit

import "time"

// HealthCheck describes a container health probe. It is shared by
// [ContainerSpec.Healthcheck] and [Dockerfile.Healthcheck].
//
// Set exactly one of Cmd (exec form, run without a shell) or Shell (run with
// the image's default shell). Zero durations and a zero Retries inherit the
// image or daemon default.
type HealthCheck struct {
	Cmd           []string
	Shell         string
	Interval      time.Duration
	Timeout       time.Duration
	StartPeriod   time.Duration
	StartInterval time.Duration
	Retries       int
}

// test returns the probe in the Engine's ["CMD", ...] / ["CMD-SHELL", ...] form.
func (h HealthCheck) test() ([]string, error) {
	switch {
	case len(h.Cmd) > 0 && h.Shell != "":
		return nil, errf("healthcheck: set Cmd or Shell, not both")
	case len(h.Cmd) > 0:
		return append([]string{"CMD"}, h.Cmd...), nil
	case h.Shell != "":
		return []string{"CMD-SHELL", h.Shell}, nil
	default:
		return nil, errf("healthcheck: Cmd or Shell is required")
	}
}
