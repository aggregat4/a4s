package web

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/imaging"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
)

const (
	maxAlt         = 300
	maxCredit      = 300
	maxLicenceName = 100
	// imageImportsShown is how many of an entry's latest imports its page
	// lists.
	imageImportsShown = 5
)

// serveMedia serves a published image to anyone. An image's bytes never
// change, so it may be kept for a year.
func (s *server) serveMedia(w http.ResponseWriter, r *http.Request) {
	s.serveImage(w, r, false)
}

// serveCuratorMedia serves any image, published or not, to curators.
func (s *server) serveCuratorMedia(w http.ResponseWriter, r *http.Request) {
	s.serveImage(w, r, true)
}

func (s *server) serveImage(w http.ResponseWriter, r *http.Request, curator bool) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	size := store.ImageSize(r.PathValue("size"))
	if size == store.SizeFull && r.PathValue("size") != "" {
		s.notFound(w, r)
		return
	}
	file, err := s.Store.ImageFile(r.Context(), id, size)
	if errors.Is(err, store.ErrNotFound) || (err == nil && !curator && !file.Published) {
		s.notFound(w, r)
		return
	}
	if err != nil {
		s.internalError(w, err)
		return
	}
	etag := `"` + file.SHA256
	if size != store.SizeFull {
		etag += "-" + string(size)
	}
	w.Header().Set("ETag", etag+`"`)
	if curator {
		w.Header().Set("Cache-Control", "private, no-cache")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	w.Header().Set("Content-Type", file.MediaType)
	http.ServeContent(w, r, "", file.Updated, bytes.NewReader(file.Data))
}

// imageForm reads what a curator sets on an image.
func imageForm(r *http.Request) (store.ImageInput, error) {
	var in store.ImageInput
	var err error
	if in.Alt, err = text(r, "alt", maxAlt, "The description"); err != nil {
		return in, err
	}
	if in.Credit, err = text(r, "credit", maxCredit, "The credit"); err != nil {
		return in, err
	}
	in.Licence = r.PostFormValue("licence")
	if !store.ValidLicence(in.Licence) {
		return in, formError("Choose the image's licence status.")
	}
	if in.LicenceName, err = text(r, "licence_name", maxLicenceName, "The licence's name"); err != nil {
		return in, err
	}
	if in.LicenceURL, err = optionalURL(r, "licence_url", "The licence's address"); err != nil {
		return in, err
	}
	if in.SourceURL, err = optionalURL(r, "source_url", "The source"); err != nil {
		return in, err
	}
	in.Published = r.PostFormValue("published") != ""
	return in, nil
}

func optionalURL(r *http.Request, field, name string) (string, error) {
	raw := r.PostFormValue(field)
	if raw == "" {
		return "", nil
	}
	u, err := webURL(raw)
	if err != nil {
		return "", formError(name + " is not a web address.")
	}
	return u, nil
}

// uploadImage adds an image a curator uploads to an entry.
func (s *server) uploadImage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	in, data, err := s.uploadForm(r)
	var processed imaging.Processed
	if err == nil {
		processed, err = imaging.Process(data, s.ImageLimits)
		if err != nil {
			err = formError("The file could not be used: " + err.Error() + ".")
		}
	}
	if err == nil {
		_, err = s.Store.AddImage(r.Context(), store.NewImage{ImageInput: in, EntryID: id, Source: store.ImageUploaded, Image: processed})
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.notFound(w, r)
		return
	case errors.Is(err, store.ErrAlreadyKnown):
		err = formError("The entry has this image already.")
	}
	if err != nil {
		s.handleFormError(w, err, func(message string) {
			s.renderEditEntry(w, r, id, http.StatusBadRequest, curatorPage{Error: message, NewImage: in})
		})
		return
	}
	http.Redirect(w, r, "/curate/entries/"+strconv.FormatInt(id, 10)+"#images", http.StatusSeeOther)
}

func (s *server) uploadForm(r *http.Request) (store.ImageInput, []byte, error) {
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return store.ImageInput{}, nil, formError("The file is larger than the portal takes.")
		}
		return store.ImageInput{}, nil, formError("The upload could not be read.")
	}
	in, err := imageForm(r)
	if err != nil {
		return in, nil, err
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		return in, nil, formError("Choose an image file.")
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, s.ImageLimits.MaxBytes+1))
	if err != nil {
		return in, nil, err
	}
	return in, data, nil
}

// importImages asks the worker to propose the images at an address.
func (s *server) importImages(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	address, err := requiredURL(r, "url", "The address")
	if err == nil {
		_, err = s.Store.QueueImageImport(r.Context(), id, address)
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.notFound(w, r)
		return
	case errors.Is(err, store.ErrAlreadyKnown):
		err = formError("Images at that address are being looked for already.")
	}
	if err != nil {
		s.handleFormError(w, err, func(message string) {
			s.renderEditEntry(w, r, id, http.StatusBadRequest, curatorPage{Error: message, ImportURL: r.PostFormValue("url")})
		})
		return
	}
	s.wakeWorker()
	http.Redirect(w, r, "/curate/entries/"+strconv.FormatInt(id, 10)+"#images", http.StatusSeeOther)
}

// findOpenImages asks the worker to search for openly licensed pictures of
// an entry.
func (s *server) findOpenImages(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	err := s.Store.QueueOpenImages(r.Context(), id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.notFound(w, r)
		return
	case err != nil && !errors.Is(err, store.ErrAlreadyKnown):
		s.internalError(w, err)
		return
	}
	s.wakeWorker()
	http.Redirect(w, r, "/curate/entries/"+strconv.FormatInt(id, 10)+"#images", http.StatusSeeOther)
}

// findOpenImagesForBare does as findOpenImages for every entry without an
// image.
func (s *server) findOpenImagesForBare(w http.ResponseWriter, r *http.Request) {
	if _, err := s.Store.QueueOpenImagesForBare(r.Context()); err != nil {
		s.internalError(w, err)
		return
	}
	s.wakeWorker()
	http.Redirect(w, r, "/curate/images", http.StatusSeeOther)
}

// updateImage saves what a curator set on one of an entry's images.
func (s *server) updateImage(w http.ResponseWriter, r *http.Request) {
	s.changeImage(w, r, func(img store.Image) error {
		in, err := imageForm(r)
		if err != nil {
			return err
		}
		return s.Store.UpdateImage(r.Context(), img.ID, in)
	})
}

func (s *server) deleteImage(w http.ResponseWriter, r *http.Request) {
	s.changeImage(w, r, func(img store.Image) error {
		return s.Store.DeleteImage(r.Context(), img.ID)
	})
}

func (s *server) moveImage(w http.ResponseWriter, r *http.Request) {
	s.changeImage(w, r, func(img store.Image) error {
		return s.Store.MoveImage(r.Context(), img.ID, r.PostFormValue("direction") == "up")
	})
}

// changeImage applies a change to an approved image and returns to its
// entry.
func (s *server) changeImage(w http.ResponseWriter, r *http.Request, change func(store.Image) error) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	img, err := s.Store.Image(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) || (err == nil && img.State != "approved") {
		s.notFound(w, r)
		return
	}
	if err != nil {
		s.internalError(w, err)
		return
	}
	if err := change(img); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.notFound(w, r)
			return
		}
		s.handleFormError(w, err, func(message string) {
			s.renderEditEntry(w, r, img.EntryID, http.StatusBadRequest, curatorPage{Error: message})
		})
		return
	}
	http.Redirect(w, r, "/curate/entries/"+strconv.FormatInt(img.EntryID, 10)+"#image-"+strconv.FormatInt(id, 10), http.StatusSeeOther)
}

// showImages lists the proposed images.
func (s *server) showImages(w http.ResponseWriter, r *http.Request) {
	s.renderImages(w, r, http.StatusOK, curatorPage{})
}

func (s *server) renderImages(w http.ResponseWriter, r *http.Request, status int, page curatorPage) {
	var err error
	if page.Images, err = s.Store.ProposedImages(r.Context()); err != nil {
		s.internalError(w, err)
		return
	}
	if page.Entries, err = s.Store.Entries(r.Context()); err != nil {
		s.internalError(w, err)
		return
	}
	page.Describing = s.Describing
	if s.OpenImages {
		page.OpenImages = true
		if page.OpenImageSearches, err = s.Store.OpenImageSearches(r.Context()); err != nil {
			s.internalError(w, err)
			return
		}
	}
	s.renderCurator(w, r, status, "images", page)
}

// approveImage makes a proposed image one of the chosen entry's images.
func (s *server) approveImage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	in, err := imageForm(r)
	entryID := formID(r, "entry")
	if err == nil && entryID == 0 {
		err = formError("Choose the entry the image belongs to.")
	}
	if err == nil {
		err = s.Store.ApproveImage(r.Context(), id, entryID, in)
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		err = formError("The image or its entry no longer exists.")
	case errors.Is(err, store.ErrNotPending):
		err = formError("The image was already reviewed.")
	case errors.Is(err, store.ErrAlreadyKnown):
		err = formError("That entry has this image already.")
	}
	if err != nil {
		s.handleFormError(w, err, func(message string) {
			s.renderImages(w, r, http.StatusBadRequest, curatorPage{Error: message})
		})
		return
	}
	http.Redirect(w, r, "/curate/images", http.StatusSeeOther)
}

func (s *server) rejectImage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	err := s.Store.RejectImage(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrNotPending) {
		err = formError("That image is no longer waiting for review.")
	}
	if err != nil {
		s.handleFormError(w, err, func(message string) {
			s.renderImages(w, r, http.StatusBadRequest, curatorPage{Error: message})
		})
		return
	}
	http.Redirect(w, r, "/curate/images", http.StatusSeeOther)
}
