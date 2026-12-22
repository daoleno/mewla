package friendsvc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"io"
	"log/slog"
	"os"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/gen2brain/webp"
	"golang.org/x/image/draw"
)

// A timeline shows pictures at a phone's width, so every image and video
// poster also gets a feed picture: at most feedWidth wide, WebP, about half
// the bytes of the upload or less. Clients read it as the media's url. The
// upload itself is kept, and is what they read when no smaller copy exists.
// The preview is the same picture a few pixels wide, small enough to travel
// inside the feed's answer and show before the picture has arrived.
const (
	feedWidth      = 1080
	feedQuality    = 70
	previewWidth   = 32
	previewQuality = 50
	feedMime       = "image/webp"
	// maxPreview bounds the data URI kept with a row.
	maxPreview = 2 << 10
)

// feedSlots bounds how many pictures are decoded at once: one of
// maxMediaSide squared takes 64 MB.
var feedSlots = make(chan struct{}, 2)

// feedPicture is what is made from an image. Data is empty when the image is
// already as small as a feed picture would be.
type feedPicture struct {
	Data          []byte
	Width, Height int
	Preview       string
}

// makeFeedPicture draws the feed picture and preview of the size bytes in source.
func makeFeedPicture(ctx context.Context, source io.Reader, size int64) (feedPicture, error) {
	select {
	case feedSlots <- struct{}{}:
		defer func() { <-feedSlots }()
	case <-ctx.Done():
		return feedPicture{}, ctx.Err()
	}
	decoded, _, err := image.Decode(source)
	if err != nil {
		return feedPicture{}, fmt.Errorf("decode: %w", err)
	}
	var out feedPicture
	full, err := encodeAtWidth(decoded, feedWidth, feedQuality)
	if err != nil {
		return feedPicture{}, err
	}
	if int64(len(full.data)) < size {
		out.Data, out.Width, out.Height = full.data, full.width, full.height
	}
	tiny, err := encodeAtWidth(decoded, previewWidth, previewQuality)
	if err != nil {
		return feedPicture{}, err
	}
	if uri := "data:" + feedMime + ";base64," + base64.StdEncoding.EncodeToString(tiny.data); len(uri) <= maxPreview {
		out.Preview = uri
	}
	return out, nil
}

type encodedPicture struct {
	data          []byte
	width, height int
}

// encodeAtWidth writes img as WebP at most width wide, never enlarged.
func encodeAtWidth(img image.Image, width, quality int) (encodedPicture, error) {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	if w > width {
		w, h = width, max(1, (h*width+w/2)/w)
	}
	scaled := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(scaled, scaled.Bounds(), img, img.Bounds(), draw.Src, nil)
	var out bytes.Buffer
	if err := webp.Encode(&out, scaled, webp.Options{Quality: quality, Method: 4}); err != nil {
		return encodedPicture{}, fmt.Errorf("encode: %w", err)
	}
	return encodedPicture{out.Bytes(), w, h}, nil
}

// errNoFeedPicture is an image no feed picture can be made of, now or later;
// any other error of addFeedPicture may be gone at the next try.
var errNoFeedPicture = errors.New("no feed picture can be made")

// addFeedPicture makes and stores the feed picture of record from source and
// fills its feed fields. A picture that cannot be made is not a refusal: the
// upload itself is shown.
func (s *Service) addFeedPicture(ctx context.Context, record *mediaRecord, source io.Reader) error {
	made, err := makeFeedPicture(ctx, source, record.Bytes)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("%w: %w", errNoFeedPicture, err)
	}
	record.Preview = made.Preview
	if len(made.Data) == 0 {
		return nil
	}
	id, err := randomHex(16)
	if err != nil {
		return err
	}
	staged, err := os.CreateTemp(s.config.TempDir, "feed-*")
	if err != nil {
		return err
	}
	defer os.Remove(staged.Name())
	defer staged.Close()
	if _, err := staged.Write(made.Data); err != nil {
		return err
	}
	key := id + "." + mediaExtension(feedMime)
	digest := sha256.Sum256(made.Data)
	if err := s.config.Media.Put(ctx, key, feedMime, staged.Name(), int64(len(made.Data)), hex.EncodeToString(digest[:])); err != nil {
		return err
	}
	record.FeedKey, record.FeedBytes, record.FeedWidth, record.FeedHeight = key, int64(len(made.Data)), made.Width, made.Height
	return nil
}

// backfillFeedPictures makes the feed pictures of media uploaded before there
// were any, or whose upload could not store one. One that cannot be made is
// tried once and keeps its upload; an object store that does not answer is
// asked again by the next sweep.
func (s *Service) backfillFeedPictures(ctx context.Context) {
	rows, err := s.config.Store.db.QueryContext(ctx,
		`SELECT `+mediaColumns+` FROM media WHERE feed_tried = 0 AND kind IN ('image', 'poster') ORDER BY created_at DESC LIMIT 200`)
	if err != nil {
		sweepChanges.Err(logger, slog.LevelWarn, "feed pictures", "could not list media without a feed picture", err)
		return
	}
	var records []mediaRecord
	for rows.Next() {
		if m, err := scanMedia(rows); err == nil {
			records = append(records, m)
		}
	}
	rows.Close()
	for _, m := range records {
		raw, err := s.readMedia(ctx, m)
		if err != nil {
			sweepChanges.Err(logger, slog.LevelWarn, "feed picture read", "could not read media to make its feed picture", err, slog.String("object", m.Key))
			continue
		}
		if err := s.addFeedPicture(ctx, &m, bytes.NewReader(raw)); err != nil {
			if ctx.Err() != nil {
				return
			}
			logger.Warn("could not make a feed picture", applog.Err(err), slog.String("object", m.Key))
			if !errors.Is(err, errNoFeedPicture) {
				continue
			}
		}
		result, err := s.config.Store.db.ExecContext(ctx,
			`UPDATE media SET feed_key = ?, feed_bytes = ?, feed_width = ?, feed_height = ?, preview = ?, feed_tried = 1 WHERE id = ? AND feed_tried = 0`,
			m.FeedKey, m.FeedBytes, m.FeedWidth, m.FeedHeight, m.Preview, m.ID)
		var changed int64
		if err == nil {
			changed, err = result.RowsAffected()
		}
		// Its post was deleted meanwhile, or the row could not be written: no
		// row names the new object, so it goes.
		if (err != nil || changed == 0) && m.FeedKey != "" {
			_ = s.config.Media.Delete(context.WithoutCancel(ctx), m.FeedKey)
		}
		if err != nil {
			sweepChanges.Err(logger, slog.LevelWarn, "feed picture record", "could not record a feed picture", err, slog.String("object", m.Key))
		}
	}
}

func (s *Service) readMedia(ctx context.Context, m mediaRecord) ([]byte, error) {
	source, err := s.config.Media.Get(ctx, m.Key)
	if err != nil {
		return nil, err
	}
	defer source.Close()
	return io.ReadAll(io.LimitReader(source, maxImageBytes))
}
