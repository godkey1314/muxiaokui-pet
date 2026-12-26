package transport

import "net/http"

// registerMinigameRoutes mounts public minigame APIs, sandboxed static asset routes,
// and Studio-gated management routes (mirrors registerLive2DRoutes).
func registerMinigameRoutes(mux *http.ServeMux, mh *minigameHandlers, enableStudio bool) {
	mux.HandleFunc("GET /api/minigames", mh.handlePublicListMinigames)
	mux.HandleFunc("POST /api/minigames/{id}/score", mh.handleReportScore)
	mux.HandleFunc("PUT /api/minigames/{id}/state", mh.handleSaveState)
	mux.HandleFunc("GET /minigames/sdk/pet-game-sdk.js", mh.handleServeSDK)
	mux.HandleFunc("GET /minigames/{id}/cover", mh.handleServeCover)
	mux.HandleFunc("GET /minigames/{id}/overrides/{slotKey}", mh.handleServeOverrideAsset)
	mux.HandleFunc("GET /minigames/{id}/{vTag}/{path...}", mh.handleServeStaticFile)

	if enableStudio {
		mux.HandleFunc("GET /api/studio/minigames", mh.handleStudioListMinigames)
		mux.HandleFunc("POST /api/studio/minigames/import", mh.handleStudioImportMinigame)
		mux.HandleFunc("GET /api/studio/minigames/template.zip", mh.handleStudioDownloadTemplateZip)
		mux.HandleFunc("PUT /api/studio/minigames/{id}", mh.handleStudioUpdateMinigame)
		mux.HandleFunc("DELETE /api/studio/minigames/{id}", mh.handleStudioDeleteMinigame)
		mux.HandleFunc("POST /api/studio/minigames/{id}/cover", mh.handleStudioUploadCover)
		mux.HandleFunc("DELETE /api/studio/minigames/{id}/cover", mh.handleStudioDeleteCover)
		mux.HandleFunc("GET /api/studio/minigames/{id}/bindings", mh.handleStudioGetBindings)
		mux.HandleFunc("PUT /api/studio/minigames/{id}/bindings", mh.handleStudioSaveBindings)
		mux.HandleFunc("POST /api/studio/minigames/{id}/overrides/assets/{key}", mh.handleStudioUploadOverrideAsset)
		mux.HandleFunc("DELETE /api/studio/minigames/{id}/overrides/assets/{key}", mh.handleStudioDeleteOverrideAsset)
		mux.HandleFunc("PUT /api/studio/minigames/{id}/overrides/texts", mh.handleStudioUpdateOverrideTexts)
		mux.HandleFunc("DELETE /api/studio/minigames/{id}/overrides/texts", mh.handleStudioResetOverrideTexts)
		mux.HandleFunc("DELETE /api/studio/minigames/{id}/score", mh.handleStudioResetScore)
		mux.HandleFunc("GET /api/studio/minigames/{id}/export", mh.handleStudioExportMinigame)
	}
}
