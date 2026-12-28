package services

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	apperrors "unwise-backend/errors"
	"unwise-backend/models"
	"unwise-backend/repository"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

const (
	maxPlaceLength    = 80
	maxNoteLength     = 500
	maxPhotosPerBill  = 10
	maxPhotosPerGroup = 300
	// MaxPhotoSize is far above what the app sends, because it makes photos smaller first.
	MaxPhotoSize = 3 << 20
	linkLasts    = 24 * time.Hour
	thumbSuffix  = "_small"
)

// PrivateFiles keeps files that can only be opened with a link that expires.
type PrivateFiles interface {
	Upload(ctx context.Context, bucket, filename string, file io.Reader, contentType string) (string, error)
	Delete(ctx context.Context, bucket, filename string) error
	SignURLs(ctx context.Context, bucket string, paths []string, lasts time.Duration) (map[string]string, error)
}

// links makes links to the files of one private bucket. They are reused for half their life, so that
// phones can keep what they already have.
type links struct {
	files  PrivateFiles
	bucket string

	mu    sync.Mutex
	known map[string]signedLink
}

type signedLink struct {
	url     string
	renewAt time.Time
}

func newLinks(files PrivateFiles, bucket string) *links {
	return &links{files: files, bucket: bucket, known: map[string]signedLink{}}
}

type MemoryService struct {
	memoryRepo  *repository.MemoryRepository
	expenseRepo repository.ExpenseRepository
	groupRepo   repository.GroupRepository
	files       PrivateFiles
	bucket      string
	photos      *links
	receipts    *links
}

func NewMemoryService(memoryRepo *repository.MemoryRepository, expenseRepo repository.ExpenseRepository, groupRepo repository.GroupRepository, files PrivateFiles, bucket, receiptsBucket string) *MemoryService {
	return &MemoryService{memoryRepo: memoryRepo, expenseRepo: expenseRepo, groupRepo: groupRepo, files: files, bucket: bucket, photos: newLinks(files, bucket), receipts: newLinks(files, receiptsBucket)}
}

// Receipts returns a link to the photo of every scanned bill in the group, by the ID of the bill. What
// is stored with the bill only names the photo, and opens nothing.
func (s *MemoryService) Receipts(ctx context.Context, groupID string) (map[string]string, error) {
	stored, err := s.memoryRepo.Receipts(ctx, groupID)
	if err != nil {
		return nil, apperrors.DatabaseError("getting receipts", err)
	}
	links, names, paths := map[string]string{}, map[string]string{}, []string{}
	for expenseID, url := range stored {
		if _, name, isOurs := strings.Cut(url, "/object/public/"+s.receipts.bucket+"/"); isOurs {
			names[expenseID] = name
			paths = append(paths, name)
		} else {
			links[expenseID] = url
		}
	}
	urls, err := s.receipts.sign(ctx, paths)
	if err != nil {
		return nil, apperrors.StorageError("making links to receipts", err)
	}
	for expenseID, name := range names {
		if urls[name] != "" {
			links[expenseID] = urls[name]
		}
	}
	return links, nil
}

func (s *MemoryService) GroupForMember(ctx context.Context, groupID, userID string) (string, error) {
	return groupID, RequireGroupMembership(ctx, s.groupRepo, groupID, userID)
}

func photoPath(groupID, photoID string) string { return groupID + "/" + photoID }

func (s *MemoryService) ByGroup(ctx context.Context, groupID string) (map[string]*models.Memory, error) {
	memories, err := s.memoryRepo.ByGroup(ctx, groupID)
	if err != nil {
		return nil, apperrors.DatabaseError("getting memories", err)
	}
	paths := []string{}
	for _, memory := range memories {
		for _, photo := range memory.Photos {
			paths = append(paths, photoPath(groupID, photo.ID), photoPath(groupID, photo.ID)+thumbSuffix)
		}
	}
	urls, err := s.photos.sign(ctx, paths)
	if err != nil {
		// Places and notes are still worth showing.
		zap.L().Error("Could not make links to photos", zap.Error(err))
	}
	for _, memory := range memories {
		for i := range memory.Photos {
			path := photoPath(groupID, memory.Photos[i].ID)
			memory.Photos[i].URL, memory.Photos[i].ThumbURL = urls[path], urls[path+thumbSuffix]
		}
		memory.Photos = slices.DeleteFunc(memory.Photos, func(p models.MemoryPhoto) bool { return p.URL == "" })
	}
	return memories, nil
}

func (s *links) sign(ctx context.Context, paths []string) (map[string]string, error) {
	now, urls, missing := time.Now(), map[string]string{}, []string{}
	s.mu.Lock()
	for path, link := range s.known {
		if now.After(link.renewAt) {
			delete(s.known, path)
		}
	}
	for _, path := range paths {
		if link, ok := s.known[path]; ok {
			urls[path] = link.url
		} else {
			missing = append(missing, path)
		}
	}
	s.mu.Unlock()
	if len(missing) == 0 {
		return urls, nil
	}
	signed, err := s.files.SignURLs(ctx, s.bucket, missing, linkLasts)
	if err != nil {
		return urls, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for path, url := range signed {
		urls[path] = url
		s.known[path] = signedLink{url, now.Add(linkLasts / 2)}
	}
	return urls, nil
}

// groupOf finds the group of a bill, for someone who is in it.
func (s *MemoryService) groupOf(ctx context.Context, expenseID, userID string) (string, error) {
	expense, err := s.expenseRepo.GetByID(ctx, expenseID)
	if apperrors.IsNotFoundError(err) {
		return "", apperrors.ExpenseNotFound()
	} else if err != nil {
		return "", apperrors.DatabaseError("getting expense", err)
	}
	return expense.GroupID, RequireGroupMembership(ctx, s.groupRepo, expense.GroupID, userID)
}

func (s *MemoryService) Save(ctx context.Context, expenseID, userID string, place, note *string, onlyFirst bool) error {
	groupID, err := s.groupOf(ctx, expenseID, userID)
	if err != nil {
		return err
	}
	if place != nil {
		*place = strings.Join(strings.Fields(*place), " ")
	}
	if note != nil {
		*note = strings.TrimSpace(*note)
	}
	if place != nil && utf8.RuneCountInString(*place) > maxPlaceLength || note != nil && utf8.RuneCountInString(*note) > maxNoteLength {
		return apperrors.InvalidRequest("That is a bit too long.")
	}
	if err := s.memoryRepo.Save(ctx, groupID, expenseID, place, note, onlyFirst); err != nil {
		return apperrors.DatabaseError("saving memory", err)
	}
	return nil
}

func isPhoto(data []byte) (contentType string, ok bool) {
	contentType = http.DetectContentType(data)
	return contentType, contentType == "image/jpeg" || contentType == "image/png" || contentType == "image/webp"
}

func (s *MemoryService) AddPhoto(ctx context.Context, expenseID, userID string, photo, thumb []byte) error {
	groupID, err := s.groupOf(ctx, expenseID, userID)
	if err != nil {
		return err
	}
	added := models.MemoryPhoto{ID: uuid.NewString(), UserID: userID}
	path := photoPath(groupID, added.ID)
	files := []struct {
		path string
		data []byte
	}{{path, photo}, {path + thumbSuffix, thumb}}
	for _, file := range files {
		contentType, ok := isPhoto(file.data)
		if !ok || len(file.data) > MaxPhotoSize {
			return apperrors.InvalidRequest("This photo cannot be used.")
		}
		if _, err := s.files.Upload(ctx, s.bucket, file.path, bytes.NewReader(file.data), contentType); err != nil {
			return apperrors.StorageError("uploading photo", err)
		}
	}
	isAdded, err := s.memoryRepo.AddPhoto(ctx, groupID, expenseID, added, maxPhotosPerBill, maxPhotosPerGroup)
	if err == nil && isAdded {
		return nil
	}
	s.deleteFiles(ctx, path)
	if err != nil {
		return apperrors.DatabaseError("adding photo", err)
	}
	return apperrors.InvalidRequest("There is no room for more photos here.")
}

func (s *MemoryService) DeletePhoto(ctx context.Context, expenseID, userID, photoID string) error {
	groupID, err := s.groupOf(ctx, expenseID, userID)
	if err != nil {
		return err
	}
	isDeleted, err := s.memoryRepo.DeletePhoto(ctx, expenseID, photoID)
	if err != nil {
		return apperrors.DatabaseError("deleting photo", err)
	}
	if isDeleted {
		s.deleteFiles(ctx, photoPath(groupID, photoID))
	}
	return nil
}

// deleteFiles does not fail the request: nothing shows a file that is left behind.
func (s *MemoryService) deleteFiles(ctx context.Context, path string) {
	for _, file := range []string{path, path + thumbSuffix} {
		if err := s.files.Delete(ctx, s.bucket, file); err != nil {
			zap.L().Warn("Could not delete a photo", zap.Error(err))
		}
	}
	s.photos.mu.Lock()
	defer s.photos.mu.Unlock()
	delete(s.photos.known, path)
	delete(s.photos.known, path+thumbSuffix)
}
