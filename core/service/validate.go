package service

import "fmt"

func (s *Service) Validate() error {
	if s.Name == "" {
		return fmt.Errorf("service name is required")
	}

	if _, err := CompileRequestHeadersRemove(s.Request.Headers, s.Request.RemoveHeaders); err != nil {
		return err
	}

	return nil
}
