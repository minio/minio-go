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
	// Checksum asks for the part's checksums. None are returned for a range,
	// and AWS S3 returns none for a completed FULL_OBJECT upload.
	Checksum bool

	rangeHeader string
	headers     map[string]string
}

// Set adds a request header, such as x-amz-request-payer or
// x-amz-expected-bucket-owner.
func (o *GetPartOptions) Set(key, value string) {
	if o.headers == nil {
		o.headers = make(map[string]string)
	}
	o.headers[http.CanonicalHeaderKey(key)] = value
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
// upload is in progress or after it completed, and returns the response
// headers. The caller must close the returned reader.
//
// A server without GetPart answers in one of three ways. MinIO and AIStor
// releases without it answer an upload in progress with ListParts, which
// GetPart reports as NotImplemented, and a completed upload with NoSuchUpload.
// AWS S3 answers MethodNotAllowed where GetPart is not available.
func (c Core) GetPart(ctx context.Context, bucketName, objectName, uploadID string, partNumber int, opts GetPartOptions) (io.ReadCloser, GetPartInfo, http.Header, error) {
	if err := s3utils.CheckValidBucketName(bucketName); err != nil {
		return nil, GetPartInfo{}, nil, err
	}
	if err := s3utils.CheckValidObjectName(objectName); err != nil {
		return nil, GetPartInfo{}, nil, err
	}
	if uploadID == "" {
		return nil, GetPartInfo{}, nil, errInvalidArgument("Upload ID cannot be empty.")
	}
	// As in UploadPart, the server enforces the upper bound.
	if partNumber <= 0 {
		return nil, GetPartInfo{}, nil, errInvalidArgument("Part number cannot be negative or equal to zero.")
	}

	urlValues := make(url.Values)
	urlValues.Set("part", "")
	urlValues.Set("partNumber", strconv.Itoa(partNumber))
	urlValues.Set("uploadId", uploadID)

	headers := make(http.Header)
	for k, v := range opts.headers {
		headers.Set(k, v)
	}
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
		return nil, GetPartInfo{}, nil, err
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		defer closeResponse(resp)
		return nil, GetPartInfo{}, nil, httpRespToErrorResponse(resp, bucketName, objectName)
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
		// A MinIO or AIStor server without GetPart answers an upload in
		// progress as ListParts.
		closeResponse(resp)
		return nil, GetPartInfo{}, nil, ErrorResponse{
			StatusCode: resp.StatusCode,
			Code:       "NotImplemented",
			Message:    "The server does not support GetPart.",
			BucketName: bucketName,
			Key:        objectName,
			RequestID:  h.Get("x-amz-request-id"),
			HostID:     h.Get("x-amz-id-2"),
		}
	}
	return resp.Body, info, h, nil
}
