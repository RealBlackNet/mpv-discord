package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/tnychn/mpv-discord/discordrpc"
	"github.com/tnychn/mpv-discord/mpvrpc"
)

var (
	client                      *mpvrpc.Client
	presence                    *discordrpc.Presence
	music_bot_id                string
	movie_bot_id                string
	copypartyBaseUrl            string
	copypartyLogin              string
	copypartyParams             string
	copypartyAlbumArtFolder     string
	copypartyMusicLibraryFolder string
	localMusicLibraryPath       string
)
var urls = map[string]string{}
var fileUrls = map[string]string{}
var albumUrls = map[string]string{}

func init() {
	log.SetOutput(os.Stdout)
	log.SetFlags(log.Lmsgprefix)

	client = mpvrpc.NewClient()
	movie_bot_id = os.Args[2]
	music_bot_id = os.Args[3]

	copypartyBaseUrl = os.Args[4]
	copypartyLogin = os.Args[5]
	copypartyParams = os.Args[6]
	copypartyAlbumArtFolder = os.Args[7]
	copypartyMusicLibraryFolder = os.Args[8]
	localMusicLibraryPath = os.Args[9]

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

func getAlbumArtUrl(path string) (tinyUrl string, err error) {
	if copypartyBaseUrl == "" {
		return "", errors.New("provide url to upload album covers")
	}
	coverPath, err := getCoverPath(path)
	if err != nil {
		return "", err
	}

	if existsUrl, ok := urls[coverPath]; ok {
		return existsUrl, nil
	}

	url, err := UploadImageToCopyparty(coverPath)
	if err != nil {
		log.Println("Error getting url:", err)
		return "", err
	}
	urls[coverPath] = url
	return url, nil
}

func getFileUrl(relativePath string) (FileUrl string) {

	if existsUrl, ok := fileUrls[relativePath]; ok {
		return existsUrl
	}
	a := share(relativePath)
	fileUrls[relativePath] = a
	return a

}
func share(relativePath string) (shareUrl string) {
	// create share and get link
	reqUrl := copypartyBaseUrl
	if copypartyLogin != "" {
		reqUrl += "?" + copypartyLogin
	} else {
		reqUrl += "?"
	}
	reqUrl += "&share"

	httpclient := &http.Client{}
	randBytes := make([]byte, 4)
	rand.Read(randBytes)
	relPath := copypartyMusicLibraryFolder + "/" + relativePath + "/"
	a := fmt.Sprintf("{\"k\":\"%s\",\"vp\":[\"%s\"],\"pw\":\"\",\"exp\":\"60\",\"perms\":[\"read\"]}", hex.EncodeToString(randBytes), relPath)
	var data = strings.NewReader(a)
	req, err := http.NewRequest("POST", reqUrl, data)
	if err != nil {
		log.Fatal(err)
	}
	req.Header.Set("Content-Type", "text/plain")
	resp, err := httpclient.Do(req)
	if err != nil {
		log.Fatal(err)
	}
	defer resp.Body.Close()
	bodyText, err := io.ReadAll(resp.Body)
	if err != nil {
		log.Fatal(err)
	}
	r, ok := strings.CutPrefix(string(bodyText), "created share:")
	r = strings.TrimSpace(r)
	if ok {
		return r
	} else {
		return ""
	}
}
func getAlbumUrl(relativePath string) (AlbumUrl string) {

	relativePath = filepath.Dir(relativePath)
	if existsUrl, ok := albumUrls[relativePath]; ok {
		return existsUrl
	}

	a := share(relativePath)

	albumUrls[relativePath] = a
	return a
}

func UploadImageToCopyparty(coverPath string) (url string, err error) {
	uploadUrl := copypartyBaseUrl
	if copypartyAlbumArtFolder != "" {
		uploadUrl += copypartyAlbumArtFolder + "?"
	} else {
		uploadUrl += "?"
	}
	if copypartyLogin != "" {
		uploadUrl += copypartyLogin + "&"
	}
	if copypartyParams != "" {
		uploadUrl += copypartyParams
	}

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
	req, _ := http.NewRequest("POST", uploadUrl, body)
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
	url, err := getAlbumArtUrl(path)
	if err == nil && url != "" {
		activity.LargeImageKey = url
		//activity.LargeImageUrl = url  // optionally provide url to the album art via clicking on album art in discord
		activity.Button1Url = url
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
	} else { //listening

		filePath, libraryFound := strings.CutPrefix(getPropertyString("path"), localMusicLibraryPath)
		if libraryFound {
			fileUrl := getFileUrl(filePath)
			if fileUrl != "" {
				activity.Button1Url = fileUrl
				activity.Button1Label = "Listen to song"
			}
			albumUrl := getAlbumUrl(filePath)
			if albumUrl != "" {
				activity.Button2Url = albumUrl + "?imgs"
				activity.Button2Label = "View album"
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

	getProperty := func(key string) (prop interface{}) {
		prop, _ = client.GetProperty(key)
		return
	}
	metaArtist := getProperty("metadata/by-key/Artist")
	if metaArtist != nil {
		presence = discordrpc.NewPresence(music_bot_id)

	} else {
		presence = discordrpc.NewPresence(movie_bot_id)

	}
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
