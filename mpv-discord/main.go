package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"os"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/tnychn/mpv-discord/discordrpc"
	"github.com/tnychn/mpv-discord/mpvrpc"
)

var (
	client       *mpvrpc.Client
	presence     *discordrpc.Presence
	copypartyUrl string
)
var urls = map[string]string{}

func init() {
	log.SetOutput(os.Stdout)
	log.SetFlags(log.Lmsgprefix)

	client = mpvrpc.NewClient()
	presence = discordrpc.NewPresence(os.Args[2])
	copypartyUrl = os.Args[3]
}

var currTime int64 = time.Now().Local().UnixMilli()

func refreshCurrTime() {
	currTime = time.Now().Local().UnixMilli()
}

func getCoverPath(path string) (coverPath string, err error) {
	coverRegexp := regexp.MustCompile(`(?i)^cover\.(jpe?g|png)$`)
	if files, err := os.ReadDir(path); err == nil {
		for _, file := range files {
			if coverRegexp.MatchString(file.Name()) {
				return path + "/" + file.Name(), nil
			}
		}
	}
	return "", fmt.Errorf("no cover image found in %s", path)
}

func getAlbumUrl(path string) (tinyUrl string, err error) {
	if copypartyUrl == "" {
		return "", errors.New("provide url to upload album covers")
	}
	coverPath, err := getCoverPath(path)
	if err != nil {
		return "", err
	}

	if existsUrl, ok := urls[coverPath]; ok {
		return existsUrl, nil
	}

	url, err := UploadImageToCopyparty(copypartyUrl, coverPath)
	if err != nil {
		log.Println("Error getting url:", err)
		return "", err
	}
	urls[coverPath] = url
	return url, nil
}

func UploadImageToCopyparty(copypartyUrl string, coverPath string) (url string, err error) {

	if err != nil {
		return "", err
	}
	file, err := os.Open(coverPath)
	if err != nil {
		return "", err
	}
	defer file.Close()

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("f", "cover.png")
	io.Copy(part, file)
	writer.Close()
	req, _ := http.NewRequest("POST", copypartyUrl, body)
	req.Header.Add("Content-Type", writer.FormDataContentType())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	bodyString := ""
	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		log.Fatal(err)
	}
	bodyString = string(bodyBytes)

	return bodyString, nil
}

func getActivity() (activity discordrpc.Activity, err error) {
	getProperty := func(key string) (prop interface{}) {
		prop, err = client.GetProperty(key)
		return
	}
	getPropertyString := func(key string) (prop string) {
		prop, err = client.GetPropertyString(key)
		return
	}

	// Large Image
	path := getPropertyString("path")
	path = path[0:strings.LastIndex(path, "/")]
	url, err := getAlbumUrl(path)
	if err == nil && url != "" {
		activity.LargeImageKey = url
		//activity.LargeImageUrl = url  // optionally provide url to the album art via clicking on album art in discord
		activity.ButtonUrl = url
	} else {
		activity.LargeImageKey = "mpv"
	}

	// Details
	title := getPropertyString("media-title")
	chapterName := getPropertyString("chapter-metadata/title")
	metaTitle := getProperty("metadata/by-key/title")
	metaArtist := getProperty("metadata/by-key/Artist")
	metaAlbum := getProperty("metadata/by-key/Album")

	if metaArtist != nil {
		activity.Name = metaArtist.(string)
	} else {
		activity.Name = title
	}

	if metaTitle != nil {
		activity.Details = metaTitle.(string)
	} else {
		activity.Details = title
	}

	activity.Type = 2 // Default to Listening to
	// State
	if metaArtist != nil {
		activity.State = metaArtist.(string)
	}
	if metaAlbum != nil {
		activity.LargeImageText = metaAlbum.(string)
	}

	if activity.State == "" {

		if vid, ok := getProperty("vid").(string); !ok || vid != "false" {
			activity.Type = 3 // Watching
		}
		activity.State += chapterName
	}

	// Small Image
	pausing := getProperty("pause")
	if activity.Type != 2 {
		// Don't show if listening
		buffering := getProperty("paused-for-cache")
		loopingFile := getPropertyString("loop-file")
		loopingPlaylist := getPropertyString("loop-playlist")
		if buffering != nil && buffering.(bool) {
			activity.SmallImageKey = "buffer"
			activity.SmallImageText = "Buffering"
		} else if pausing != nil && pausing.(bool) {
			activity.SmallImageKey = "pause"
			activity.SmallImageText = "Paused"
		} else if loopingFile != "no" || loopingPlaylist != "no" {
			activity.SmallImageKey = "loop"
			activity.SmallImageText = "Looping"
		} else {
			activity.SmallImageKey = "play"
			activity.SmallImageText = "Playing"
		}
		if percentage := getProperty("percent-pos"); percentage != nil {
			activity.SmallImageText += fmt.Sprintf(" (%d%%)", int(percentage.(float64)))
		}
		if pcount := getProperty("playlist-count"); pcount != nil && int(pcount.(float64)) > 1 {
			if ppos := getProperty("playlist-pos-1"); ppos != nil {
				activity.SmallImageText += fmt.Sprintf(" [%d/%d]", int(ppos.(float64)), int(pcount.(float64)))
			}
		}
	}

	// Timestamps
	_duration := getProperty("duration")
	durationMillis := int64(_duration.(float64))
	_timePos := getProperty("time-pos")
	timePosMills := int64(_timePos.(float64))

	startTimePos := currTime - (timePosMills * 1000)
	duration := startTimePos + (durationMillis * 1000)

	if pausing != nil && !pausing.(bool) {
		activity.Timestamps = &discordrpc.ActivityTimestamps{
			Start: startTimePos,
			End:   duration,
		}
		refreshCurrTime()
	}
	return
}

func openClient() {
	if err := client.Open(os.Args[1]); err != nil {
		log.Fatalln(err)
	}
	log.Println("(mpv-ipc): connected")
}

func openPresence() {
	// try until success
	for range time.Tick(500 * time.Millisecond) {
		if client.IsClosed() {
			return // stop trying when mpv shuts down
		}
		if err := presence.Open(); err == nil {
			break // break when successfully opened
		}
	}
	log.Println("(discord-ipc): connected")
}

func main() {
	defer func() {
		if !client.IsClosed() {
			if err := client.Close(); err != nil {
				log.Fatalln(err)
			}
			log.Println("(mpv-ipc): disconnected")
		}
		if !presence.IsClosed() {
			if err := presence.Close(); err != nil {
				log.Fatalln(err)
			}
			log.Println("(discord-ipc): disconnected")
		}
	}()

	openClient()
	go openPresence()

	for range time.Tick(time.Second) {
		activity, err := getActivity()
		// log.Printf("(discord-ipc): activity: %+v\n", activity)
		if err != nil {
			if errors.Is(err, syscall.EPIPE) {
				break
			} else if !errors.Is(err, io.EOF) {
				log.Println(err)
				continue
			}
		}
		if !presence.IsClosed() {
			go func() {
				if err = presence.Update(activity); err != nil {
					if errors.Is(err, syscall.EPIPE) {
						// close it before retrying
						if err = presence.Close(); err != nil {
							log.Fatalln(err)
						}
						log.Println("(discord-ipc): reconnecting...")
						go openPresence()
					} else if !errors.Is(err, io.EOF) {
						log.Println(err)
					}
				}
			}()
		}
	}
}
