package encoder

import (
	"github.com/nijaru/brotli/internal/common"
	"github.com/nijaru/brotli/internal/common/tables"
)

func initEncoderDictionary(dict *common.EncoderDictionary) {
	dict.Words = common.GetDictionary()
	dict.Hash_table = tables.StaticDictionaryHash[:]
	dict.Buckets = tables.StaticDictionaryBuckets[:]
}
