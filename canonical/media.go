package canonical

// MediaType classifies a media attachment.
type MediaType string

const (
	MediaImage MediaType = "image"
	MediaFile  MediaType = "file" // datasheet PDF, manual...
	MediaVideo MediaType = "video"
)

// Media is one media attachment on a product or variant. Adapters resolve
// source-local files (e.g. ERP-exported image files) to URLs or staged paths.
type Media struct {
	Type     MediaType
	URL      string
	Alt      LocalizedString
	Position int
	// Main marks the primary image; at most one per product/variant scope.
	Main bool

	Custom map[string]any
}
