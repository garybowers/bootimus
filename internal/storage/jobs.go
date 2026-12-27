package storage

import (
	"time"

	"bootimus/internal/models"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func listJobs(db *gorm.DB) ([]*models.Job, error) {
	var jobs []*models.Job
	if err := db.Order("id DESC").Find(&jobs).Error; err != nil {
		return nil, err
	}
	return jobs, nil
}

func getJob(db *gorm.DB, id uint) (*models.Job, error) {
	var job models.Job
	if err := db.First(&job, id).Error; err != nil {
		return nil, err
	}
	return &job, nil
}

func createJob(db *gorm.DB, job *models.Job) error {
	return db.Create(job).Error
}

func updateJob(db *gorm.DB, job *models.Job) error {
	return db.Model(job).Select("*").Omit("ID", "CreatedAt").Updates(job).Error
}

func deleteJobs(db *gorm.DB, ids []uint) error {
	if len(ids) == 0 {
		return nil
	}
	return db.Where("id IN ?", ids).Delete(&models.Job{}).Error
}

func deleteJobsFinishedBefore(db *gorm.DB, cutoff time.Time) (int64, error) {
	res := db.Where("finished_at IS NOT NULL AND finished_at < ?", cutoff).Delete(&models.Job{})
	return res.RowsAffected, res.Error
}

func listJobDismissals(db *gorm.DB) ([]models.JobDismissal, error) {
	var dismissals []models.JobDismissal
	if err := db.Find(&dismissals).Error; err != nil {
		return nil, err
	}
	return dismissals, nil
}

func saveJobDismissal(db *gorm.DB, dismissal *models.JobDismissal) error {
	return db.Clauses(clause.OnConflict{UpdateAll: true}).Create(dismissal).Error
}

func deleteJobDismissalsBefore(db *gorm.DB, cutoff time.Time) (int64, error) {
	res := db.Where("dismissed_at < ?", cutoff).Delete(&models.JobDismissal{})
	return res.RowsAffected, res.Error
}

func (s *SQLiteStore) ListJobs() ([]*models.Job, error)    { return listJobs(s.db) }
func (s *SQLiteStore) GetJob(id uint) (*models.Job, error) { return getJob(s.db, id) }
func (s *SQLiteStore) CreateJob(job *models.Job) error     { return createJob(s.db, job) }
func (s *SQLiteStore) UpdateJob(job *models.Job) error     { return updateJob(s.db, job) }
func (s *SQLiteStore) DeleteJobs(ids []uint) error         { return deleteJobs(s.db, ids) }
func (s *SQLiteStore) DeleteJobsFinishedBefore(cutoff time.Time) (int64, error) {
	return deleteJobsFinishedBefore(s.db, cutoff)
}
func (s *SQLiteStore) ListJobDismissals() ([]models.JobDismissal, error) {
	return listJobDismissals(s.db)
}
func (s *SQLiteStore) SaveJobDismissal(dismissal *models.JobDismissal) error {
	return saveJobDismissal(s.db, dismissal)
}
func (s *SQLiteStore) DeleteJobDismissalsBefore(cutoff time.Time) (int64, error) {
	return deleteJobDismissalsBefore(s.db, cutoff)
}

func (s *PostgresStore) ListJobs() ([]*models.Job, error)    { return listJobs(s.db) }
func (s *PostgresStore) GetJob(id uint) (*models.Job, error) { return getJob(s.db, id) }
func (s *PostgresStore) CreateJob(job *models.Job) error     { return createJob(s.db, job) }
func (s *PostgresStore) UpdateJob(job *models.Job) error     { return updateJob(s.db, job) }
func (s *PostgresStore) DeleteJobs(ids []uint) error         { return deleteJobs(s.db, ids) }
func (s *PostgresStore) DeleteJobsFinishedBefore(cutoff time.Time) (int64, error) {
	return deleteJobsFinishedBefore(s.db, cutoff)
}
func (s *PostgresStore) ListJobDismissals() ([]models.JobDismissal, error) {
	return listJobDismissals(s.db)
}
func (s *PostgresStore) SaveJobDismissal(dismissal *models.JobDismissal) error {
	return saveJobDismissal(s.db, dismissal)
}
func (s *PostgresStore) DeleteJobDismissalsBefore(cutoff time.Time) (int64, error) {
	return deleteJobDismissalsBefore(s.db, cutoff)
}
