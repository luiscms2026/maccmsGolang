// Package imagefetch implements the D10 「图片下载链」 execution body — the
// collect.image queue worker and its two collaborators. It is the part of the
// v11 cover-image pipeline that service/collect/images deliberately left out of
// scope: that slice only decides *whether* to enqueue (SyncPolicy / Dispatcher
// / PicReplaceable); this slice performs the download itself:
//
//   - RemoteImageFetcher — fetch a remote cover through the SSRF-guarded
//     source.SafeHTTPClient, detect the real image type by magic bytes
//     (content is authoritative, never Content-Type or URL suffix), and land
//     the bytes in the object store (先写对象再切引用, via the annex service).
//   - ImageJob — the collect.image worker: fetch → conditionally switch the
//     vod/art/manga (and actor/role/website) pic field from the original
//     remote URL to the stored object key only while it still holds that URL
//     → clear the failure ledger on success.
//   - ImageSyncFailureRecorder — the image_sync_failure ledger (the #err 台账
//     that replaced the v10 `#err` URL marker): upsert on failure, delete on
//     success. The content field itself is never modified, so a failed
//     download leaves the remote URL in place and the next ingest re-dispatches
//     it (the PicReplaceable / `#err` semantics).
//
// It is self-contained and side-effect free: the outbound getter, the object
// store and the failure ledger are injected through small interfaces, so the
// integrator wires source.SafeHTTPClient, annex.Service and a GORM
// image_sync_failure adapter without this package changing. Tests run against
// in-memory implementations with synthetic bytes only; no network, bucket,
// database or real data is involved.
package imagefetch
