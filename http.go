package main

import (
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
)

var snapshotWait = 5 * time.Second

func newHTTPServer() *http.Server {
	return &http.Server{
		Addr:              Config.Server.HTTPPort,
		Handler:           newRouter(),
		ReadHeaderTimeout: 5 * time.Second,
	}
}

func newRouter() *gin.Engine {
	if Config.Server.Debug {
		gin.SetMode(gin.DebugMode)
	} else {
		gin.SetMode(gin.ReleaseMode)
	}
	router := gin.New()
	router.Use(gin.Recovery())
	if Config.Server.Debug {
		router.Use(gin.Logger())
	}
	router.LoadHTMLGlob("web/templates/*")
	router.GET("/", indexPage)
	router.GET("/player/:suuid", indexPage)
	router.GET("/play/mjpeg/:suuid", playMJPEG)
	router.GET("/snapshot/:suuid", snapshot)
	router.StaticFS("/static", http.Dir("web/static"))
	return router
}

func indexPage(c *gin.Context) {
	first, all := Config.List()
	suuid := c.Param("suuid")
	if suuid == "" {
		suuid = first
	}
	c.HTML(http.StatusOK, "index.tmpl", gin.H{
		"port":     Config.Server.HTTPPort,
		"suuid":    suuid,
		"suuidMap": all,
		"version":  "2",
	})
}

func playMJPEG(c *gin.Context) {
	suuid := c.Param("suuid")
	if !Config.Has(suuid) {
		c.String(http.StatusNotFound, "stream not found\n")
		return
	}
	id, ch, ok := Config.AddViewer(suuid)
	if !ok {
		c.String(http.StatusNotFound, "stream not found\n")
		return
	}
	defer Config.RemoveViewer(suuid, id)
	Config.RunIFNotRun(suuid)

	c.Header("Content-Type", "multipart/x-mixed-replace;boundary=myboundary")
	c.Header("Cache-Control", "no-cache, no-store, must-revalidate")
	c.Header("Connection", "close")
	c.Header("Pragma", "no-cache")
	c.Header("Expires", "0")
	c.Status(http.StatusOK)

	noVideo := time.NewTimer(10 * time.Second)
	defer noVideo.Stop()
	for {
		select {
		case <-c.Request.Context().Done():
			return
		case <-noVideo.C:
			return
		case frame, ok := <-ch:
			if !ok {
				return
			}
			if !noVideo.Stop() {
				select {
				case <-noVideo.C:
				default:
				}
			}
			noVideo.Reset(10 * time.Second)
			if err := writeMJPEG(c.Writer, frame); err != nil {
				return
			}
			if fl, ok := c.Writer.(http.Flusher); ok {
				fl.Flush()
			}
		}
	}
}

func snapshot(c *gin.Context) {
	suuid := c.Param("suuid")
	if !Config.Has(suuid) {
		c.String(http.StatusNotFound, "stream not found\n")
		return
	}
	id, _, ok := Config.AddViewer(suuid)
	if !ok {
		c.String(http.StatusNotFound, "stream not found\n")
		return
	}
	defer Config.RemoveViewer(suuid, id)
	Config.RunIFNotRun(suuid)

	deadline := time.NewTimer(snapshotWait)
	defer deadline.Stop()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		if jpg, ok := Config.LatestJPEG(suuid); ok {
			c.Data(http.StatusOK, "image/jpeg", jpg)
			return
		}
		select {
		case <-c.Request.Context().Done():
			return
		case <-deadline.C:
			c.String(http.StatusNotFound, "no frame\n")
			return
		case <-tick.C:
		}
	}
}

func writeMJPEG(w io.Writer, frame []byte) error {
	header := "\r\n--myboundary\r\nContent-Type: image/jpeg\r\nContent-Length: " + strconv.Itoa(len(frame)) + "\r\nX-Timestamp: 0.000000\r\n\r\n"
	if _, err := io.WriteString(w, header); err != nil {
		return err
	}
	_, err := w.Write(frame)
	return err
}
