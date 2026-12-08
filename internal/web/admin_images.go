package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path"
	"strings"

	"github.com/mikaelo/booking.rudbeckia.nu/internal/i18n"
	"github.com/mikaelo/booking.rudbeckia.nu/internal/store"
)

// Pictures for the guides. An admin drags a photo onto the guide's text, the
// page sends it here, and gets back the Markdown to put where it was dropped —
// the way a comment on a pull request works. The picture is kept in the
// database, named by its content, and served to the house behind the house
// password like the guide it belongs to.

// uploadPrefix is how a guide refers to an uploaded picture, as opposed to
// one built into the binary under static/guides/.
const uploadPrefix = "uploads/"

// maxImageBytes is plenty for a phone photo and keeps the database sane.
const maxImageBytes = 10 << 20

// imageTypes are the pictures a browser can show, and their file endings.
var imageTypes = map[string]string{
	"image/jpeg": ".jpg",
	"image/png":  ".png",
	"image/gif":  ".gif",
	"image/webp": ".webp",
}

type uploadReply struct {
	Path     string `json:"path,omitempty"`
	URL      string `json:"url,omitempty"`
	Markdown string `json:"markdown,omitempty"`
	Error    string `json:"error,omitempty"`
}

func (s *Server) handleImageUpload(w http.ResponseWriter, r *http.Request, v *view) {
	reply := func(status int, body uploadReply) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(body)
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxImageBytes+1<<20)
	file, header, err := r.FormFile("file")
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			reply(http.StatusRequestEntityTooLarge, uploadReply{Error: i18n.T(v.Lang, "upload.toobig", maxImageBytes>>20)})
			return
		}
		reply(http.StatusBadRequest, uploadReply{Error: i18n.T(v.Lang, "upload.failed")})
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxImageBytes+1))
	if err != nil {
		reply(http.StatusBadRequest, uploadReply{Error: i18n.T(v.Lang, "upload.failed")})
		return
	}
	if len(data) > maxImageBytes {
		reply(http.StatusRequestEntityTooLarge, uploadReply{Error: i18n.T(v.Lang, "upload.toobig", maxImageBytes>>20)})
		return
	}
	// What the bytes are, not what the browser or the file name says.
	ctype := http.DetectContentType(data)
	ext, ok := imageTypes[ctype]
	if !ok {
		reply(http.StatusUnsupportedMediaType, uploadReply{Error: i18n.T(v.Lang, "upload.notimage")})
		return
	}
	sum := sha256.Sum256(data)
	name := hex.EncodeToString(sum[:])[:20] + ext
	original := path.Base(strings.ReplaceAll(header.Filename, "\\", "/"))

	entry := s.audit(r, v, "image.upload", uploadPrefix+name)
	entry.After = "file: " + uploadPrefix + name + "\noriginal: " + original + "\ntype: " + ctype + "\n"
	img := store.Image{Name: name, ContentType: ctype, Data: data, Original: original}
	if err := s.store.SaveImage(r.Context(), img, entry); err != nil {
		s.log.Error("save uploaded image", "err", err)
		reply(http.StatusInternalServerError, uploadReply{Error: i18n.T(v.Lang, "upload.failed")})
		return
	}
	alt := strings.TrimSuffix(original, path.Ext(original))
	alt = strings.NewReplacer("[", "", "]", "", "_", " ", "-", " ").Replace(alt)
	reply(http.StatusOK, uploadReply{
		Path:     uploadPrefix + name,
		URL:      s.asset(uploadPrefix + name),
		Markdown: "![" + alt + "](" + uploadPrefix + name + ")",
	})
}

func (s *Server) handleImage(w http.ResponseWriter, r *http.Request, v *view) {
	img, err := s.store.GetImage(r.Context(), r.PathValue("name"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", img.ContentType)
	// The name is the content, so the picture never changes. Private: it is
	// behind the house password, and no shared cache should keep it.
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	w.Write(img.Data)
}

// imageExists reports whether a guide's picture is there to show: built in,
// or uploaded.
func (s *Server) imageExists(ctx context.Context, file string) bool {
	if name, ok := strings.CutPrefix(file, uploadPrefix); ok {
		return s.store.HasImage(ctx, name)
	}
	_, ok := s.assets[file]
	return ok
}
