package s3spike

import "gocloud.dev/gcerrors"

func blobCode(err error) string { return gcerrors.Code(err).String() }
