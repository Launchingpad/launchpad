package tracker

// SetAfterBulkInsert installs the bulk-create test hook.
func (s *Service) SetAfterBulkInsert(f func(i int) error) { s.afterBulkInsert = f }
