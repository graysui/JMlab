// Package jmlab 提供 JMlab 外部 HTTP 模块通用协议外壳、配置隔离、有界队列与脱敏日志。
package jmlab

import (
	"errors"
	"net/http"
)

// ErrNotFound 表示上游确认条目不存在。
var ErrNotFound = errors.New("未找到对应内容")

// BusinessError 表示应以非认证 4xx（默认 424 Failed Dependency）透传给宿主的中文业务错误，
// 宿主不会将其计入连接健康失败或熔断模块。
type BusinessError struct {
	Status  int
	Message string
}

func (e *BusinessError) Error() string { return e.Message }

// NewBusinessError 构造 424 业务错误。
func NewBusinessError(msg string) error {
	return &BusinessError{Status: http.StatusFailedDependency, Message: msg}
}

type Capabilities struct {
	SupportedTypes        []string `json:"supportedTypes"`
	SupportsSearch        bool     `json:"supportsSearch"`
	SupportsRankings      bool     `json:"supportsRankings"`
	SupportsStreams       bool     `json:"supportsStreams"`
	AvailableRankingTypes []string `json:"availableRankingTypes,omitempty"`
}

type SearchRequest struct {
	Query    string `json:"query"`
	ItemType string `json:"itemType"`
	Page     int    `json:"page"`
	PageSize int    `json:"pageSize"`
}

type MediaSummary struct {
	SourceID      string            `json:"sourceId"`
	Title         string            `json:"title"`
	OriginalTitle string            `json:"originalTitle,omitempty"`
	ItemType      string            `json:"itemType"`
	ReleaseDate   string            `json:"releaseDate,omitempty"`
	PosterURL     string            `json:"posterUrl,omitempty"`
	SourceURL     string            `json:"sourceUrl,omitempty"`
	ProviderIDs   map[string]string `json:"providerIds,omitempty"`
	Rank          int               `json:"rank,omitempty"`
}

type SearchResponse struct {
	Items []MediaSummary `json:"items"`
	Total int            `json:"total"`
}

type DetailRequest struct {
	SourceID    string            `json:"sourceId"`
	ProviderIDs map[string]string `json:"providerIds,omitempty"`
}

type Entity struct {
	Name         string            `json:"name"`
	Role         string            `json:"role"`
	SourceID     string            `json:"sourceId,omitempty"`
	OriginalName string            `json:"originalName,omitempty"`
	AvatarURL    string            `json:"avatarUrl,omitempty"`
	ProviderIDs  map[string]string `json:"providerIds,omitempty"`
	Extra        map[string]any    `json:"extra,omitempty"`
}

type Image struct {
	Type     string `json:"type"`
	URL      string `json:"url"`
	Label    string `json:"label,omitempty"`
	Priority int    `json:"priority,omitempty"`
}

type MediaDetail struct {
	SourceID        string            `json:"sourceId"`
	ItemType        string            `json:"itemType"`
	Title           string            `json:"title"`
	OriginalTitle   string            `json:"originalTitle,omitempty"`
	Overview        string            `json:"overview,omitempty"`
	ReleaseDate     string            `json:"releaseDate,omitempty"`
	ProductionYear  *int              `json:"productionYear,omitempty"`
	RuntimeSeconds  *int              `json:"runtimeSeconds,omitempty"`
	Rating          *float64          `json:"rating,omitempty"`
	RatingCount     *int              `json:"ratingCount,omitempty"`
	SourceURL       string            `json:"sourceUrl,omitempty"`
	IsAdult         bool              `json:"isAdult"`
	ProviderIDs     map[string]string `json:"providerIds,omitempty"`
	Entities        []Entity          `json:"entities,omitempty"`
	Images          []Image           `json:"images,omitempty"`
	ExtraAttributes map[string]any    `json:"extraAttributes,omitempty"`
}

type RankingsRequest struct {
	RankingType string `json:"rankingType"`
	Period      string `json:"period"`
	Page        int    `json:"page"`
}

type RankingsResponse struct {
	RankingType string         `json:"rankingType"`
	Period      string         `json:"period"`
	ObservedAt  string         `json:"observedAt"`
	Items       []MediaSummary `json:"items"`
}

type DiscoverRequest struct {
	ItemID      string            `json:"itemId"`
	Title       string            `json:"title"`
	ItemType    string            `json:"itemType"`
	ProviderIDs map[string]string `json:"providerIds,omitempty"`
	Extra       map[string]any    `json:"extra,omitempty"`
}

type StreamCandidate struct {
	CandidateID      string         `json:"candidateId"`
	Label            string         `json:"label"`
	Protocol         string         `json:"protocol"`
	Quality          string         `json:"quality,omitempty"`
	Language         string         `json:"language,omitempty"`
	IsPreview        bool           `json:"isPreview"`
	EncryptedPayload string         `json:"encryptedPayload,omitempty"`
	Media            *MediaMetadata `json:"media,omitempty"`
}

type DiscoverResponse struct {
	Candidates   []StreamCandidate `json:"candidates"`
	Pending      bool              `json:"pending,omitempty"`
	RetryAfterMS int               `json:"retryAfterMs,omitempty"`
}

type ResolveRequest struct {
	CandidateID      string            `json:"candidateId"`
	EncryptedPayload string            `json:"encryptedPayload"`
	ClientHeaders    map[string]string `json:"clientHeaders,omitempty"`
}

type MediaMetadata struct {
	Container       string       `json:"container,omitempty"`
	DurationSeconds *int         `json:"durationSeconds,omitempty"`
	SizeBytes       *int64       `json:"sizeBytes,omitempty"`
	Tracks          []MediaTrack `json:"tracks,omitempty"`
}

type MediaTrack struct {
	Index     int    `json:"index"`
	Type      string `json:"type"`
	Codec     string `json:"codec,omitempty"`
	Language  string `json:"language,omitempty"`
	Title     string `json:"title,omitempty"`
	Width     int    `json:"width,omitempty"`
	Height    int    `json:"height,omitempty"`
	Channels  int    `json:"channels,omitempty"`
	IsDefault bool   `json:"isDefault,omitempty"`
	IsForced  bool   `json:"isForced,omitempty"`
}

type Subtitle struct {
	URL      string `json:"url"`
	Language string `json:"language,omitempty"`
	Label    string `json:"label,omitempty"`
	Format   string `json:"format,omitempty"`
}

type ResolvedStream struct {
	StreamURL       string            `json:"streamUrl"`
	Protocol        string            `json:"protocol"`
	RequiredHeaders map[string]string `json:"requiredHeaders,omitempty"`
	ExpiresAt       string            `json:"expiresAt,omitempty"`
	DirectPlay      bool              `json:"directPlay"`
	RequiresProxy   bool              `json:"requiresProxy"`
	Media           *MediaMetadata    `json:"media,omitempty"`
	Subtitles       []Subtitle        `json:"subtitles,omitempty"`
}

type ProbeRequest struct {
	CandidateID      string `json:"candidateId"`
	EncryptedPayload string `json:"encryptedPayload"`
}

type ProbeResponse struct {
	Healthy    bool   `json:"healthy"`
	StatusCode int    `json:"statusCode"`
	DurationMS int64  `json:"durationMs"`
	Error      string `json:"error,omitempty"`
}

type ActionRequest struct {
	Input map[string]any `json:"input"`
}

type ActionResult struct {
	Message     string           `json:"message,omitempty"`
	Values      map[string]any   `json:"values,omitempty"`
	Items       []map[string]any `json:"items,omitempty"`
	ConfigPatch map[string]any   `json:"configPatch,omitempty"`
}
