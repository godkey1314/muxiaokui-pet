package protocol

type Live2DDisplayConfig struct {
	Scale   float64 `json:"scale"`
	OffsetX float64 `json:"offsetX"`
	OffsetY float64 `json:"offsetY"`
}

type Live2DModelLabels struct {
	Expressions  map[string]string `json:"expressions"`
	MotionGroups map[string]string `json:"motionGroups"`
}

type UpdateLive2DLabelsRequest struct {
	Expressions  map[string]string `json:"expressions"`
	MotionGroups map[string]string `json:"motionGroups"`
}

type Live2DModelView struct {
	ID              string              `json:"id"`
	Name            string              `json:"name"`
	Description     string              `json:"description"`
	Builtin         bool                `json:"builtin"` // Retained as false for wire compatibility with existing clients.
	Active          bool                `json:"active"`
	EntryFile       string              `json:"entryFile"`
	ModelURL        string              `json:"modelUrl,omitempty"`
	PreviewModelURL string              `json:"previewModelUrl,omitempty"`
	ExpressionCount int                 `json:"expressionCount"`
	MotionGroupCnt  int                 `json:"motionGroupCount"`
	Expressions     []string            `json:"expressions"`
	MotionGroups    []string            `json:"motionGroups"`
	LipSyncParams   []string            `json:"lipSyncParams"`
	FileCount       int                 `json:"fileCount"`
	TotalBytes      int64               `json:"totalBytes"`
	VersionTag      string              `json:"versionTag"`
	Display         Live2DDisplayConfig `json:"display"`
	Labels          Live2DModelLabels   `json:"labels"`
}

type Live2DListResponse struct {
	Live2DDir     string            `json:"live2dDir"`
	ActiveModelID string            `json:"activeModelId"`
	Items         []Live2DModelView `json:"items"`
}

type ActiveLive2DResponse struct {
	ID            string              `json:"id"`
	Name          string              `json:"name"`
	Description   string              `json:"description"`
	Builtin       bool                `json:"builtin"` // Retained as false for wire compatibility with existing clients.
	EntryFile     string              `json:"entryFile"`
	ModelURL      string              `json:"modelUrl"`
	Expressions   []string            `json:"expressions"`
	MotionGroups  []string            `json:"motionGroups"`
	LipSyncParams []string            `json:"lipSyncParams"`
	VersionTag    string              `json:"versionTag"`
	Display       Live2DDisplayConfig `json:"display"`
	Labels        Live2DModelLabels   `json:"labels"`
}

type UpdateLive2DModelRequest struct {
	Name        *string              `json:"name,omitempty"`
	Description *string              `json:"description,omitempty"`
	Display     *Live2DDisplayConfig `json:"display,omitempty"`
}

type SetActiveLive2DRequest struct {
	ModelID string `json:"modelId"`
}

type Live2DDeleteResponse struct {
	Status        string `json:"status"`
	ID            string `json:"id"`
	ActiveModelID string `json:"activeModelId"`
}

type PreviewLive2DDisplayRequest struct {
	Display Live2DDisplayConfig `json:"display"`
}
