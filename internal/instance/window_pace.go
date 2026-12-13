package instance

import "fmt"

const (
	DefaultWindowMargin = 5
	DefaultWindowStop   = 95
)

func (f *fileSupervisor) windowPacing(s *Supervisor, key string) error {
	s.WindowPace = f.WindowPace
	s.WindowMargin, s.WindowStop = DefaultWindowMargin, DefaultWindowStop
	for _, setting := range []struct {
		name   string
		value  *float64
		target *float64
	}{
		{"window_margin", f.WindowMargin, &s.WindowMargin},
		{"window_stop", f.WindowStop, &s.WindowStop},
	} {
		if setting.value == nil {
			continue
		}
		if *setting.value < 0 || *setting.value > 100 {
			return fmt.Errorf("config: key %q: must be between 0 and 100", key+"."+setting.name)
		}
		*setting.target = *setting.value
	}
	return nil
}
