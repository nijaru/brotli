package encoder

/* Copyright 2016 Google Inc. All Rights Reserved.

   Distributed under MIT license.
   See file LICENSE for detail or copy at https://opensource.org/licenses/MIT
*/

// Limits the two-pass fragment encoder block and scratch buffer size.
const kCompressFragmentTwoPassBlockSize uint = 1 << 18
