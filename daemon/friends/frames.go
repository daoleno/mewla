package friends

import (
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// What an auto post's picture check sees of a video: the first frame, the last
// frame and one frame about every videoFrameEvery seconds between, at most
// maxVideoSamples of those, each as a picture of its own.
const (
	videoFrameEvery = 4.0
	maxVideoSamples = 12
	frameSide       = 1024
)

// VideoFrames are the frames pulled from a prepared video for the picture
// check, and whether the video carries sound the check cannot hear.
type VideoFrames struct {
	// Files are frame pictures (absolute paths, in time order).
	Files []string
	// Audio is true when the video has an audio track.
	Audio bool
}

// frameTimes says which seconds of a video of the given length are looked at:
// the first frame, the last, and an even sampling between them (about every
// videoFrameEvery seconds, at most maxVideoSamples, none closer than a second
// to another). A video too short to sample inside is just its two ends.
func frameTimes(seconds float64) []float64 {
	if seconds <= 0 {
		return nil
	}
	last := math.Max(0, math.Round((seconds-0.1)*10)/10)
	interior := min(int(math.Ceil(seconds/videoFrameEvery))-1, maxVideoSamples)
	if last >= 2 {
		interior = min(interior, int(last)-1)
	} else {
		interior = 0
	}
	times := []float64{0}
	for i := 1; i <= interior; i++ {
		times = append(times, math.Round(last*float64(i)/float64(interior+1)*10)/10)
	}
	if last >= 1 {
		times = append(times, last)
	}
	return times
}

// frameName names a frame after the second it shows, so a check can say which
// one leaks and the log can repeat it.
func frameName(second float64) string {
	return fmt.Sprintf("video-frame-%05.1fs.jpg", second)
}

// frameSecond reads the second out of a frame's name; false when the name is
// not one of ours.
func frameSecond(name string) (float64, bool) {
	name = filepath.Base(name)
	if !strings.HasPrefix(name, "video-frame-") || !strings.HasSuffix(name, "s.jpg") {
		return 0, false
	}
	value, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimPrefix(name, "video-frame-"), "s.jpg"), 64)
	return value, err == nil
}

// ExtractFrames pulls the frames frameTimes names out of a prepared video (the
// copy that would really go out) into dir as JPEGs, each decoded again and
// written as pixels only, the way every picture is. It needs ffmpeg.
func ExtractFrames(ctx context.Context, video MediaFile, videoPath, dir string) (VideoFrames, error) {
	ffmpeg, ffprobe, err := lookFFmpeg()
	if err != nil {
		return VideoFrames{}, refuse("a video's frames need ffmpeg (with ffprobe) on this computer")
	}
	ctx, cancel := context.WithTimeout(ctx, ffmpegTimeout)
	defer cancel()
	found, err := runProbe(ctx, ffprobe, videoPath)
	if err != nil {
		return VideoFrames{}, refuse("the video could not be read for its frames")
	}
	var out VideoFrames
	for _, stream := range found.Streams {
		if stream.CodecType == "audio" {
			out.Audio = true
		}
	}
	seconds, _ := strconv.ParseFloat(found.Format.Duration, 64)
	if seconds <= 0 {
		seconds = float64(video.DurationMS) / 1000
	}
	times := frameTimes(seconds)
	if len(times) == 0 {
		return VideoFrames{}, refuse("the video has no length to take frames from")
	}
	scale := fmt.Sprintf("scale='if(gt(iw,ih),min(%d,iw),-2)':'if(gt(iw,ih),-2,min(%d,ih))'", frameSide, frameSide)
	for _, at := range times {
		raw := filepath.Join(dir, fmt.Sprintf("raw-%05.1f.jpg", at))
		args := []string{"-nostdin", "-y", "-v", "error", "-ss", strconv.FormatFloat(at, 'f', 2, 64), "-i", videoPath,
			"-frames:v", "1", "-map_metadata", "-1", "-vf", scale, "-q:v", "3", "-update", "1", raw}
		if output, err := exec.CommandContext(ctx, ffmpeg, args...).CombinedOutput(); err != nil {
			return VideoFrames{}, refuse("could not take the frame at %.1f s: %s", at, firstLine(string(output)))
		}
		prepared, err := prepareImage(raw, dir)
		_ = os.Remove(raw)
		if err != nil {
			return VideoFrames{}, refuse("could not take the frame at %.1f s", at)
		}
		named := filepath.Join(dir, frameName(at))
		if err := os.Rename(filepath.Join(dir, prepared.File), named); err != nil {
			return VideoFrames{}, err
		}
		out.Files = append(out.Files, named)
	}
	return out, nil
}
