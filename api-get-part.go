/*
 * MinIO Go Library for Amazon S3 Compatible Cloud Storage
 * Copyright 2026 MinIO, Inc.
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package minio

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/minio/minio-go/v7/pkg/s3utils"
)

// Values of GetPartInfo.UploadStatus.
const (
	// MultipartUploadInProgress means CompleteMultipartUpload has not been
	// called. The part can still be replaced by another UploadPart.
	MultipartUploadInProgress = "IN_PROGRESS"
	// MultipartUploadCompleted means the upload completed and the part is
	// immutable.
	MultipartUploadCompleted = "COMPLETED"
)

// GetPartOptions are the options for GetPart.
type GetPartOptions struct {
	// Checksum asks the server to return the part's checksums.
	Checksum bool

	rangeHeader string
}

// SetRange reads only bytes start to end of the part. It takes the same
// arguments as GetObjectOptions.SetRange.
func (o *GetPartOptions) SetRange(start, end int64) error {
	var g GetObjectOptions
	if err := g.SetRange(start, end); err != nil {
		return err
	}
	o.rangeHeader = g.Header().Get("Range")
	return nil
}

// GetPartInfo describes the part returned by GetPart.
type GetPartInfo struct {
	// ETag is the part's entity tag.
	ETag string
	// Size is the number of bytes in the response body.
	Size int64
	// ContentRange is set when a range of the part was requested.
	ContentRange string
	// UploadStatus is MultipartUploadInProgress or MultipartUploadCompleted.
	UploadStatus string
	VersionID    string
	StorageClass string

	ServerSideEncryption string
	SSEKMSKeyID          string

	ChecksumCRC32     string
	ChecksumCRC32C    string
	ChecksumSHA1      string
	ChecksumSHA256    string
	ChecksumCRC64NVME string
	ChecksumMD5       string
	ChecksumSHA512    string
	ChecksumXXHash64  string
	ChecksumXXHash3   string
	ChecksumXXHash128 string
}

// GetPart reads part partNumber of the multipart upload uploadID, while the
// upload is in progress or after it completed. The caller must close the
// returned reader.
func (c Core) GetPart(ctx context.Context, bucketName, objectName, uploadID string, partNumber int, opts GetPartOptions) (io.ReadCloser, GetPartInfo, error) {
	if err := s3utils.CheckValidBucketName(bucketName); err != nil {
		return nil, GetPartInfo{}, err
	}
	if err := s3utils.CheckValidObjectName(objectName); err != nil {
		return nil, GetPartInfo{}, err
	}
	if uploadID == "" {
		return nil, GetPartInfo{}, errInvalidArgument("Upload ID cannot be empty.")
	}
	if maxParts := c.limits.maxPartsCount(); partNumber < 1 || int64(partNumber) > maxParts {
		return nil, GetPartInfo{}, errInvalidArgument("Part number must be between 1 and " + strconv.FormatInt(maxParts, 10) + ".")
	}

	urlValues := make(url.Values)
	urlValues.Set("part", "")
	urlValues.Set("partNumber", strconv.Itoa(partNumber))
	urlValues.Set("uploadId", uploadID)

	headers := make(http.Header)
	if opts.rangeHeader != "" {
		headers.Set("Range", opts.rangeHeader)
	}
	if opts.Checksum {
		headers.Set("x-amz-checksum-mode", "ENABLED")
	}

	resp, err := c.executeMethod(ctx, http.MethodGet, requestMetadata{
		bucketName:       bucketName,
		objectName:       objectName,
		queryValues:      urlValues,
		customHeader:     headers,
		contentSHA256Hex: emptySHA256Hex,
	})
	if err != nil {
		return nil, GetPartInfo{}, err
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		defer closeResponse(resp)
		return nil, GetPartInfo{}, httpRespToErrorResponse(resp, bucketName, objectName)
	}

	h := resp.Header
	info := GetPartInfo{
		ETag:                 trimEtag(h.Get("ETag")),
		Size:                 resp.ContentLength,
		ContentRange:         h.Get("Content-Range"),
		UploadStatus:         h.Get("X-Amz-Multipart-Upload-Status"),
		VersionID:            h.Get(amzVersionID),
		StorageClass:         h.Get(amzStorageClass),
		ServerSideEncryption: h.Get("X-Amz-Server-Side-Encryption"),
		SSEKMSKeyID:          h.Get("X-Amz-Server-Side-Encryption-Aws-Kms-Key-Id"),
		ChecksumCRC32:        h.Get(amzChecksumCRC32),
		ChecksumCRC32C:       h.Get(amzChecksumCRC32C),
		ChecksumSHA1:         h.Get(amzChecksumSHA1),
		ChecksumSHA256:       h.Get(amzChecksumSHA256),
		ChecksumCRC64NVME:    h.Get(amzChecksumCRC64NVME),
		ChecksumMD5:          h.Get(amzChecksumMD5),
		ChecksumSHA512:       h.Get(amzChecksumSHA512),
		ChecksumXXHash64:     h.Get(amzChecksumXXHash64),
		ChecksumXXHash3:      h.Get(amzChecksumXXHash3),
		ChecksumXXHash128:    h.Get(amzChecksumXXHash128),
	}
	if info.UploadStatus == "" {
		// A server without GetPart answers the request as ListParts.
		closeResponse(resp)
		return nil, GetPartInfo{}, ErrorResponse{
			StatusCode: http.StatusNotImplemented,
			Code:       "NotImplemented",
			Message:    "The server does not support GetPart.",
			BucketName: bucketName,
			Key:        objectName,
		}
	}
	if info.Size < 0 {
		if n, err := strconv.ParseInt(strings.TrimSpace(h.Get("Content-Length")), 10, 64); err == nil {
			info.Size = n
		}
	}
	return resp.Body, info, nil
}
