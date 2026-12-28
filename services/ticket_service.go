package services

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	apperrors "unwise-backend/errors"
	"unwise-backend/models"
	"unwise-backend/repository"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

const (
	MaxTicketPages     = 10
	maxTicketsPerGroup = 100
	maxTicketTitle     = 80
	// The phone gets the pictures right away and keeps them, so a link that leaks is soon worthless.
	ticketLinkLasts = 10 * time.Minute
)

type TicketService struct {
	ticketRepo *repository.TicketRepository
	groupRepo  repository.GroupRepository
	files      PrivateFiles
	bucket     string
}

func NewTicketService(ticketRepo *repository.TicketRepository, groupRepo repository.GroupRepository, files PrivateFiles, bucket string) *TicketService {
	return &TicketService{ticketRepo: ticketRepo, groupRepo: groupRepo, files: files, bucket: bucket}
}

// ticketPath starts with the group and then has the ID of the ticket, for the clean-up.
func ticketPath(groupID, ticketID string, page int) string {
	return fmt.Sprintf("%s/%s_%d", groupID, ticketID, page)
}

func (s *TicketService) ByGroup(ctx context.Context, groupID, userID string) ([]models.Ticket, error) {
	if err := RequireGroupMembership(ctx, s.groupRepo, groupID, userID); err != nil {
		return nil, err
	}
	tickets, err := s.ticketRepo.ByGroup(ctx, groupID, userID)
	if err != nil {
		return nil, apperrors.DatabaseError("getting tickets", err)
	}
	paths := []string{}
	for _, t := range tickets {
		for page := range t.Pages {
			paths = append(paths, ticketPath(groupID, t.ID, page))
		}
	}
	if len(paths) == 0 {
		return tickets, nil
	}
	urls, err := s.files.SignURLs(ctx, s.bucket, paths, ticketLinkLasts)
	if err != nil {
		// Phones that have the pictures already can still show them.
		zap.L().Error("Could not make links to tickets", zap.Error(err))
	}
	for i := range tickets {
		for page := range tickets[i].Pages {
			if url := urls[ticketPath(groupID, tickets[i].ID, page)]; url != "" {
				tickets[i].URLs = append(tickets[i].URLs, url)
			}
		}
	}
	return tickets, nil
}

// check tidies what someone typed.
func (s *TicketService) check(ctx context.Context, groupID string, t *models.Ticket) error {
	t.Title = strings.TrimSpace(t.Title)
	if length := utf8.RuneCountInString(t.Title); length == 0 || length > maxTicketTitle {
		return apperrors.InvalidRequest("Give it a short name.")
	}
	if t.Day != nil {
		if _, err := time.Parse(time.DateOnly, *t.Day); err != nil {
			return apperrors.InvalidRequest("That is not a date.")
		}
	}
	if t.People == nil {
		return nil
	}
	members, err := s.groupRepo.GetMembers(ctx, groupID)
	if err != nil {
		return apperrors.DatabaseError("getting members", err)
	}
	for _, person := range t.People {
		if !slices.ContainsFunc(members, func(m models.User) bool { return m.ID == person }) {
			return apperrors.InvalidRequest("Pick people from this group.")
		}
	}
	return nil
}

func (s *TicketService) Add(ctx context.Context, groupID string, t models.Ticket, pages [][]byte) error {
	if err := RequireGroupMembership(ctx, s.groupRepo, groupID, t.UserID); err != nil {
		return err
	}
	if err := s.check(ctx, groupID, &t); err != nil {
		return err
	}
	if len(pages) == 0 || len(pages) > MaxTicketPages {
		return apperrors.InvalidRequest(fmt.Sprintf("A ticket can have up to %d pages.", MaxTicketPages))
	}
	types := []string{}
	for _, page := range pages {
		contentType, ok := isPhoto(page)
		if !ok || len(page) > MaxPhotoSize {
			return apperrors.InvalidRequest("This file cannot be used.")
		}
		types = append(types, contentType)
	}
	t.ID, t.Pages = uuid.NewString(), len(pages)
	for i, page := range pages {
		if _, err := s.files.Upload(ctx, s.bucket, ticketPath(groupID, t.ID, i), bytes.NewReader(page), types[i]); err != nil {
			s.deleteFiles(ctx, groupID, t.ID, i)
			return apperrors.StorageError("uploading ticket", err)
		}
	}
	isAdded, err := s.ticketRepo.Add(ctx, groupID, t, maxTicketsPerGroup)
	if err == nil && isAdded {
		return nil
	}
	s.deleteFiles(ctx, groupID, t.ID, len(pages))
	if err != nil {
		return apperrors.DatabaseError("adding ticket", err)
	}
	return apperrors.InvalidRequest("This group has a lot of tickets. Delete some first.")
}

func (s *TicketService) groupToChange(ctx context.Context, id, userID string) (string, error) {
	groupID, err := s.ticketRepo.GroupToChange(ctx, id, userID)
	if err != nil {
		return "", apperrors.DatabaseError("getting ticket", err)
	}
	if groupID == "" {
		return "", apperrors.NotFound("Ticket")
	}
	return groupID, nil
}

func (s *TicketService) Change(ctx context.Context, userID string, t models.Ticket) error {
	groupID, err := s.groupToChange(ctx, t.ID, userID)
	if err != nil {
		return err
	}
	if err := s.check(ctx, groupID, &t); err != nil {
		return err
	}
	if err := s.ticketRepo.Change(ctx, t); err != nil {
		return apperrors.DatabaseError("changing ticket", err)
	}
	return nil
}

func (s *TicketService) Delete(ctx context.Context, id, userID string) error {
	groupID, err := s.groupToChange(ctx, id, userID)
	if err != nil {
		return err
	}
	pages, err := s.ticketRepo.Delete(ctx, id)
	if err != nil {
		return apperrors.DatabaseError("deleting ticket", err)
	}
	s.deleteFiles(ctx, groupID, id, pages)
	return nil
}

// deleteFiles does not fail the request: nothing shows a file that is left behind, and the clean-up
// removes it.
func (s *TicketService) deleteFiles(ctx context.Context, groupID, id string, pages int) {
	for page := range pages {
		if err := s.files.Delete(ctx, s.bucket, ticketPath(groupID, id, page)); err != nil {
			zap.L().Warn("Could not delete a ticket page", zap.Error(err))
		}
	}
}
