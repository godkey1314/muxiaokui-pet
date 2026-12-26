package protocol

const (
	UpdatePackageKindWeb       = "web"
	UpdatePackageKindServer    = "server"
	UpdatePackageKindLaunchers = "launchers"
	UpdatePackageKindFull      = "full"

	UpdateStateIdle        = "idle"
	UpdateStateChecking    = "checking"
	UpdateStateAvailable   = "available"
	UpdateStateDownloading = "downloading"
	UpdateStateStaging     = "staging"
	UpdateStateStaged      = "staged"
	UpdateStateApplying    = "applying"
	UpdateStateError       = "error"
)

// UpdateManifest is the static latest.json contract hosted on Cloudflare Pages/R2 or custom mirrors.
type UpdateManifest struct {
	SchemaVersion           int               `json:"schemaVersion"`
	Version                 string            `json:"version"`
	Channel                 string            `json:"channel,omitempty"`
	PublishedAt             string            `json:"publishedAt,omitempty"`
	MinCompatibleVersion    string            `json:"minCompatibleVersion,omitempty"`
	Changelog               string            `json:"changelog,omitempty"`
	FallbackPageURL         string            `json:"fallbackPageUrl,omitempty"`
	VoiceRequirementsSHA256 map[string]string `json:"voiceRequirementsSha256,omitempty"`
	Packages                []UpdatePackage   `json:"packages"`
}

// UpdatePackage describes one downloadable component archive inside UpdateManifest.
type UpdatePackage struct {
	ID            string   `json:"id"`
	Kind          string   `json:"kind"` // web | server | launchers | full
	URLs          []string `json:"urls"`
	SHA256        string   `json:"sha256"`
	SizeBytes     int64    `json:"sizeBytes"`
	ContentSHA256 string   `json:"contentSha256,omitempty"`
}

// UpdateConfig persists user-configurable update source preferences in app_settings.
type UpdateConfig struct {
	ManifestURL string `json:"manifestUrl"`
	Channel     string `json:"channel"`
	AutoCheck   bool   `json:"autoCheck"`
}

// UpdateConfigPatch updates a subset of update preferences without overwriting or clearing omitted fields.
type UpdateConfigPatch struct {
	ManifestURL *string `json:"manifestUrl,omitempty"`
	Channel     *string `json:"channel,omitempty"`
	AutoCheck   *bool   `json:"autoCheck,omitempty"`
}

// UpdateCheckRequest allows optionally checking a specific manifest URL without saving it first.
type UpdateCheckRequest struct {
	ManifestURL string `json:"manifestUrl,omitempty"`
}

// UpdateApplyRequest controls which desktop launcher(s) should be reopened after an in-place swap.
type UpdateApplyRequest struct {
	RelaunchMode string `json:"relaunchMode,omitempty"` // "" (auto) | "player" | "studio" | "both"
}

// UpdateAvailableInfo summarizes a detected newer release and its required incremental downloads.
type UpdateAvailableInfo struct {
	Version              string   `json:"version"`
	Channel              string   `json:"channel,omitempty"`
	PublishedAt          string   `json:"publishedAt,omitempty"`
	Changelog            string   `json:"changelog,omitempty"`
	FallbackPageURL      string   `json:"fallbackPageUrl,omitempty"`
	IncompatibleReason   string   `json:"incompatibleReason,omitempty"`
	VoiceDepsChanged     bool     `json:"voiceDepsChanged"`
	RequiredPackageIDs   []string `json:"requiredPackageIds"`
	TotalDownloadBytes   int64    `json:"totalDownloadBytes"`
	SignatureVerified    bool     `json:"signatureVerified"`
	CanAutoDownload      bool     `json:"canAutoDownload"`
	RequiresManualReinst bool     `json:"requiresManualReinstall"`
}

// UpdateDownloadProgress tracks active online download and verification progress.
type UpdateDownloadProgress struct {
	CurrentPackageID string `json:"currentPackageId,omitempty"`
	CompletedFiles   int    `json:"completedFiles"`
	TotalFiles       int    `json:"totalFiles"`
	DownloadedBytes  int64  `json:"downloadedBytes"`
	TotalBytes       int64  `json:"totalBytes"`
	Percent          int    `json:"percent"`
	Detail           string `json:"detail,omitempty"`
}

// UpdateStagedInfo describes a verified, unpacked update sitting ready for --apply-update.
type UpdateStagedInfo struct {
	TargetVersion    string   `json:"targetVersion"`
	Source           string   `json:"source"` // "online" | "local"
	Components       []string `json:"components"`
	VoiceDepsChanged bool     `json:"voiceDepsChanged"`
	StagedAt         string   `json:"stagedAt"`
}

// UpdateLastResult persists the outcome of the most recent --apply-update attempt on disk.
type UpdateLastResult struct {
	Status        string `json:"status"` // "succeeded" | "rolled_back" | "failed"
	FromVersion   string `json:"fromVersion"`
	TargetVersion string `json:"targetVersion"`
	RolledBack    bool   `json:"rolledBack"`
	Message       string `json:"message,omitempty"`
	BackupDir     string `json:"backupDir,omitempty"`
	FinishedAt    string `json:"finishedAt"`
}

// UpdateStatus is returned by GET /api/app/update/status.
type UpdateStatus struct {
	CurrentVersion  string                  `json:"currentVersion"`
	BinaryVersion   string                  `json:"binaryVersion"`
	CurrentCommit   string                  `json:"commit"`
	CurrentChannel  string                  `json:"channel"`
	State           string                  `json:"state"`
	Config          UpdateConfig            `json:"config"`
	HasUpdateSource bool                    `json:"hasUpdateSource"`
	HasUpdate       bool                    `json:"hasUpdate"`
	Available      *UpdateAvailableInfo    `json:"available,omitempty"`
	Progress       *UpdateDownloadProgress `json:"progress,omitempty"`
	Staged         *UpdateStagedInfo       `json:"staged,omitempty"`
	LastResult     *UpdateLastResult       `json:"lastResult,omitempty"`
	LastCheckedAt  string                  `json:"lastCheckedAt,omitempty"`
	Error          string                  `json:"error,omitempty"`
}
