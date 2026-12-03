package main

import (
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
)

var (
	snapshotWait = 5 * time.Second
	snapshotTick = 50 * time.Millisecond
	mjpegIdle    = 10 * time.Second
	idleTick     = 200 * time.Millisecond
)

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
	return router
}

func indexPage(c *gin.Context) {
	first, all := Config.List()
	suuid := c.Param("suuid")
	if suuid == "" {
		suuid = first
	}
	c.HTML(http.StatusOK, "index.tmpl", gin.H{
		"suuid":      suuid,
		"streams":    all,
		"hasStreams": len(all) > 0,
		"known":      suuid != "" && Config.Has(suuid),
	})
}

func playMJPEG(c *gin.Context) {
	suuid := c.Param("suuid")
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

	deadline := time.Now().Add(mjpegIdle)
	tick := time.NewTicker(idleTick)
	defer tick.Stop()
	for {
		select {
		case <-c.Request.Context().Done():
			return
		case <-tick.C:
			if time.Now().After(deadline) {
				return
			}
		case frame, ok := <-ch:
			if !ok {
				return
			}
			if err := writeMJPEG(c.Writer, frame); err != nil {
				return
			}
			flush(c.Writer)
			deadline = time.Now().Add(mjpegIdle)
		}
	}
}

func snapshot(c *gin.Context) {
	suuid := c.Param("suuid")
	id, _, ok := Config.AddViewer(suuid)
	if !ok {
		c.String(http.StatusNotFound, "stream not found\n")
		return
	}
	defer Config.RemoveViewer(suuid, id)
	Config.RunIFNotRun(suuid)

	deadline := time.NewTimer(snapshotWait)
	defer deadline.Stop()
	tick := time.NewTicker(snapshotTick)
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

func flush(w http.ResponseWriter) {
	if fl, ok := w.(http.Flusher); ok {
		fl.Flush()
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
