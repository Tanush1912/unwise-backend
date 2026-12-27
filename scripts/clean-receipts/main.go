// Deletes photos that nothing uses: receipts that someone scanned and did not save, and memories
// of groups that are gone. Only lists them unless started with -delete.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	bucket         = "receipts"
	memoriesBucket = "memories"
	// minAge protects receipts that someone is still working on, even if they left the page open
	// for days.
	minAge = 7 * 24 * time.Hour
	// lostPhotoWindow is how long before a scanned bill its own scan can have been made.
	lostPhotoWindow = 30 * time.Minute
	pageSize        = 1000
)

type photo struct {
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	Metadata  struct {
		Size int64 `json:"size"`
	} `json:"metadata"`
}

type bill struct {
	ID          string    `json:"id"`
	SplitMethod string    `json:"type"`
	Photo       *string   `json:"receipt_image_url"`
	CreatedAt   time.Time `json:"created_at"`
}

// unused returns the photos that are safe to delete.
func unused(photos []photo, bills []bill, now time.Time) []photo {
	var result []photo
	for _, p := range photos {
		if now.Sub(p.CreatedAt) < minAge || isNeeded(p, bills) {
			continue
		}
		result = append(result, p)
	}
	return result
}

func isNeeded(p photo, bills []bill) bool {
	for _, b := range bills {
		if b.Photo != nil && *b.Photo != "" {
			if strings.Contains(*b.Photo, p.Name) {
				return true
			}
			continue
		}
		// Old versions could lose the photo of a scanned bill. This may be the one.
		if age := b.CreatedAt.Sub(p.CreatedAt); b.SplitMethod == "ITEMIZED" && age >= 0 && age <= lostPhotoWindow {
			return true
		}
	}
	return false
}

type client struct{ url, key string }

func (c client) call(method, path string, body, result any) error {
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(method, c.url+path, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("apikey", c.key)
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		return fmt.Errorf("%s %s: status %d: %s", method, path, resp.StatusCode, data)
	}
	return json.Unmarshal(data, result)
}

// all reads every page. A missing page would make photos look unused, so any error stops the run.
func all[T any](page func(before []T) ([]T, error)) ([]T, error) {
	var result []T
	for {
		items, err := page(result)
		if err != nil {
			return nil, err
		}
		if len(items) == 0 {
			return result, nil
		}
		result = append(result, items...)
	}
}

// unusedMemories returns the photos of bills and groups that are gone for good.
func (c client) unusedMemories(now time.Time) ([]string, error) {
	list := func(prefix string) ([]photo, error) {
		return all(func(before []photo) (page []photo, err error) {
			err = c.call(http.MethodPost, "/storage/v1/object/list/"+memoriesBucket, map[string]any{
				"prefix": prefix, "limit": pageSize, "offset": len(before), "sortBy": map[string]string{"column": "name", "order": "asc"},
			}, &page)
			return page, err
		})
	}
	// Every group has its own folder.
	folders, err := list("")
	if err != nil {
		return nil, fmt.Errorf("listing memories: %w", err)
	}
	result := []string{}
	for _, folder := range folders {
		files, err := list(folder.Name)
		if err != nil {
			return nil, fmt.Errorf("listing memories: %w", err)
		}
		rows, err := all(func(before []struct{ ID string }) (page []struct{ ID string }, err error) {
			after := ""
			if len(before) > 0 {
				after = "&id=gt." + before[len(before)-1].ID
			}
			err = c.call(http.MethodGet, fmt.Sprintf("/rest/v1/memory_photos?select=id&group_id=eq.%s&order=id&limit=%d%s", folder.Name, pageSize, after), nil, &page)
			return page, err
		})
		if err != nil {
			return nil, fmt.Errorf("listing photos of memories: %w", err)
		}
		used := map[string]bool{}
		for _, row := range rows {
			used[row.ID] = true
		}
		for _, file := range files {
			if !used[strings.TrimSuffix(file.Name, "_small")] && now.Sub(file.CreatedAt) >= minAge {
				result = append(result, folder.Name+"/"+file.Name)
			}
		}
	}
	return result, nil
}

func (c client) delete(bucket string, names []string) error {
	for len(names) > 0 {
		batch := names[:min(len(names), 100)]
		names = names[len(batch):]
		var deleted []photo
		if err := c.call(http.MethodDelete, "/storage/v1/object/"+bucket, map[string]any{"prefixes": batch}, &deleted); err != nil {
			return fmt.Errorf("deleting photos: %w", err)
		}
		log.Printf("deleted %d from %s", len(deleted), bucket)
	}
	return nil
}

func main() {
	shouldDelete := flag.Bool("delete", false, "delete the photos instead of only listing them")
	flag.Parse()
	c := client{strings.TrimSuffix(os.Getenv("SUPABASE_URL"), "/"), os.Getenv("SUPABASE_SERVICE_ROLE_KEY")}
	if c.url == "" || c.key == "" {
		log.Fatal("SUPABASE_URL and SUPABASE_SERVICE_ROLE_KEY are required")
	}

	// Photos first: one that is attached to a bill in between is then still seen as used.
	photos, err := all(func(before []photo) (page []photo, err error) {
		err = c.call(http.MethodPost, "/storage/v1/object/list/"+bucket, map[string]any{
			"prefix": "", "limit": pageSize, "offset": len(before), "sortBy": map[string]string{"column": "name", "order": "asc"},
		}, &page)
		return page, err
	})
	if err != nil {
		log.Fatal("listing photos: ", err)
	}
	bills, err := all(func(before []bill) (page []bill, err error) {
		// Counting from the start would skip a bill whenever an earlier one is deleted meanwhile.
		after := ""
		if len(before) > 0 {
			after = "&id=gt." + before[len(before)-1].ID
		}
		err = c.call(http.MethodGet, fmt.Sprintf("/rest/v1/expenses?select=id,type,receipt_image_url,created_at&order=id&limit=%d%s", pageSize, after), nil, &page)
		return page, err
	})
	if err != nil {
		log.Fatal("listing bills: ", err)
	}
	// A deleted bill can be put back, and then needs its photo.
	deleted, err := all(func(before []struct{ ID, Photo string }) (page []struct{ ID, Photo string }, err error) {
		after := ""
		if len(before) > 0 {
			after = "&id=gt." + before[len(before)-1].ID
		}
		err = c.call(http.MethodGet, fmt.Sprintf("/rest/v1/expense_history?select=id,photo:before->>receipt_image_url&action=eq.deleted&before->>receipt_image_url=not.is.null&order=id&limit=%d%s", pageSize, after), nil, &page)
		return page, err
	})
	if err != nil {
		log.Fatal("listing deleted bills: ", err)
	}
	for _, d := range deleted {
		bills = append(bills, bill{ID: d.ID, Photo: &d.Photo})
	}
	if len(bills) == 0 {
		log.Fatal("found no bills at all, which cannot be right")
	}

	names, size := []string{}, int64(0)
	for _, p := range unused(photos, bills, time.Now()) {
		names = append(names, p.Name)
		size += p.Metadata.Size
	}
	log.Printf("%d photos, %d bills, %d photos unused (%d MB)", len(photos), len(bills), len(names), size>>20)
	memories, err := c.unusedMemories(time.Now())
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("%d files of memories unused", len(memories))
	if !*shouldDelete {
		for _, name := range append(names, memories...) {
			fmt.Println(name)
		}
		return
	}
	if err := c.delete(bucket, names); err != nil {
		log.Fatal(err)
	}
	if err := c.delete(memoriesBucket, memories); err != nil {
		log.Fatal(err)
	}
}
