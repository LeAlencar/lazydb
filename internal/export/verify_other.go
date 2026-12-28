//go:build !unix

package export

import "os"

const deliveryReadFlags = os.O_RDONLY
