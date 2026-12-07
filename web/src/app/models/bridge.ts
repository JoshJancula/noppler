/** Wails returns exported Go field names on bound structs. */
export interface ProgressEvent {
  Stage: string;
  Percent: number;
  Message: string;
  /** Position in a list of like work (face 2 of 3 while cloaking), from 1; 0 when unused. */
  Item: number;
  Items: number;
}

export interface HistoryEntry {
  ID: string;
  Input: string;
  Output: string;
  Action: string;
  Mode: string;
  Strategy: string;
  Kind: string;
  FinishedAt: string;
  DurationMs: number;
  Items: number;
  Location: number;
  Device: number;
  Time: number;
  Other: number;
}

export interface ScrubItem {
  Label: string;
  Value: string;
  /** Decimal degrees, south and west negative, for a location Value that names a position. */
  Lat?: number;
  Lon?: number;
  /** The town nearest Lat and Lon, looked up offline. */
  Place?: NearestPlace;
}

/** The nearest address OpenStreetMap knows to a position, as envelope lines; Found is false when there is none. */
export interface AddressResult {
  Found: boolean;
  Lines: string[];
}

/**
 * A populated place near a position: Region is the state or province, and may
 * be empty; Km is the distance to its centre; Within is true when the position
 * is likely inside the place.
 */
export interface NearestPlace {
  Name: string;
  Region: string;
  Country: string;
  Km: number;
  Within: boolean;
}

export interface ScrubGroup {
  Category: "location" | "device" | "time" | "other";
  Items: ScrubItem[];
}

export interface ScrubResult {
  Input: string;
  Output: string;
  Format: string;
  Groups?: ScrubGroup[];
  HasLocation: boolean;
  Verified: boolean;
  Error?: string;
}

export interface FileItem {
  Input: string;
  Output: string;
  /** When true, this file is overwritten instead of writing a sibling copy. */
  ReplaceOriginal?: boolean;
}

export interface RunRequest {
  Inspect: boolean;
  Scrub: boolean;
  Doppler: boolean;
  /** Read-only audio cue report; exclusive with the other actions. */
  Analyze?: boolean;
  Mode: string;
  Strategy: string;
  KeepOrientation: boolean;
  Mono: boolean;
  /** Destroy strength in (0, 1]; 0 uses the backend default. */
  Strength: number;
  Decoy: boolean;
  /** Overwrite inputs via a temp-file write. Ignored for inspect-only. */
  ReplaceOriginal: boolean;
  /** Optional per-file replace flags aligned with the remembered file list. */
  ReplaceFiles?: boolean[];
}

export interface RunResult {
  Output: string;
  ScrubResults?: ScrubResult[];
  DidDoppler: boolean;
  DidScrub: boolean;
  InspectOnly: boolean;
  AnalyzeResults?: AnalyzeResult[];
  /** Set for an anti-doppler run on media: cues before and after. */
  Comparisons?: AnalyzeCompare[] | null;
}

/** One processed file's audio cues before and after processing. */
export interface AnalyzeCompare {
  Input: string;
  Output: string;
  Before: AnalyzeResult;
  After: AnalyzeResult;
}

export type PassKind = "unknown" | "road" | "propeller" | "jet" | "helicopter" | "aircraft";

export interface AnalyzePass {
  ClosestSec: number;
  SpeedMS: number;
  DistanceM: number;
  /** Speeds and distances whose curve fits nearly as well as the best. */
  SpeedLoMS?: number;
  SpeedHiMS?: number;
  DistanceLoM?: number;
  DistanceHiM?: number;
  /** False when the range is wide or the bend too sharp to state a speed. */
  SpeedClear?: boolean;
  DistanceClear?: boolean;
  /** Seconds the pitch takes to bend, and the fraction it falls. */
  BendSec?: number;
  PitchDrop?: number;
  /**
   * Not confirmed: the pitch steps down too fast to tell a pass from an
   * engine changing revs or a voice. Listed, not counted as a vehicle.
   */
  Possible?: boolean;
  /** Possible because it was heard only below 400 Hz, too faintly to tell from a voice. */
  Faint?: boolean;
  /** Possible because its closest moment falls on speech-like syllables: probably a voice. */
  Voice?: boolean;
  Weak?: boolean;
  /** The clip holds only part of the bend: closest moment, speed and distance unclear. */
  Partial?: boolean;
  /** Found by the long-window search (a distant source). */
  Slow?: boolean;
  Harmonics: number;
  FundamentalHz: number;
  Z: number;
  DenseComb: boolean;
  /** Best guess at the source, from speed, distance and pitch. */
  Kind?: PassKind;
  KindLikely?: boolean;
  /** Rest frequencies of the pass's lines (Hz). */
  Lines?: number[] | null;
  CurveFromSec?: number;
  CurveToSec?: number;
  /** Doppler scale per spectrogram column; heard Hz = line * scale. */
  Scale?: number[] | null;
  /** Close-up of the pass (null when there is nothing to show). */
  Detail?: PassDetail | null;
}

/**
 * A pass close-up: linear frequency, each frequency's median level
 * subtracted. Levels (base64) is row-major Rows by Cols, row 0 at LoHz; 255
 * is RangeDB over the median. Scale per column; heard Hz = line * scale.
 */
export interface PassDetail {
  FromSec: number;
  ToSec: number;
  LoHz: number;
  HiHz: number;
  Rows: number;
  Cols: number;
  RangeDB: number;
  Levels: string | null;
  Scale: number[] | null;
  Lines: number[] | null;
}

export interface AnalyzeSpectrum {
  LoHz: number;
  HiHz: number;
  /** dB relative to the speech band's typical level, log-spaced. */
  DB: number[] | null;
}

export interface AnalyzeSpectrogram {
  LoHz: number;
  HiHz: number;
  Seconds: number;
  Rows: number;
  Cols: number;
  RangeDB: number;
  /** Level 255 on the Spectrum's dB scale. */
  TopDB?: number;
  /** Row-major levels 0-255 (row 0 lowest), base64 from Go []byte. */
  Levels: string | null;
}

/** Engine-like noise without a pitch to follow. Slow marks a long low
 * rumble, listed as possible. */
export interface AnalyzeNoise {
  FromSec: number;
  ToSec: number;
  PeakSec: number;
  RiseDB: number;
  Slow: boolean;
  /** A rumble shaped like an aircraft miles off (low-heavy, highs absorbed, not gusty). */
  Distant?: boolean;
  /** Distant, judged on the whole recording: no quieter stretch to rise from, so RiseDB is 0. */
  Whole?: boolean;
}

/** A stretch the sound classifier hears as an aircraft; possible only.
 * Score is 0-1; Traffic marks a peak that also sounds like road traffic. */
export interface AnalyzeSound {
  FromSec: number;
  ToSec: number;
  PeakSec: number;
  Score: number;
  Traffic: boolean;
}

export interface AnalyzeLine {
  Hz: number;
  DB: number;
  Segments: number;
  Of: number;
}

/** Audio cue report for one file. Band levels are dB relative to the speech
 * band; -120 means silent. */
export interface AnalyzeResult {
  Input: string;
  Error: string;
  Seconds: number;
  SampleRate: number;
  Channels: number;
  Passes: AnalyzePass[];
  Noise?: AnalyzeNoise[] | null;
  Aircraft?: AnalyzeSound[] | null;
  Lines: AnalyzeLine[];
  MainsHz: number;
  MainsExcessDB: number;
  Below40DB: number;
  Low60to250DB: number;
  AboveSpeechDB: number;
  Stereo: boolean;
  StereoIdentical: boolean;
  Correlation: number;
  LevelDiffDB: number;
  LagSpreadUS: number;
  Spectrum?: AnalyzeSpectrum;
  Spectrogram?: AnalyzeSpectrogram;
}

/** Where the window can play a local file from. */
export interface MediaPreview {
  URL: string;
  Video: boolean;
}

export type RedactStyle = "box" | "blur" | "cloak";
export type RedactLevelId = "light" | "standard" | "strong";

/** A box in upright, full-resolution photo pixels (right and bottom edges exclusive) and how it hides the face. */
export interface RedactBox {
  X: number;
  Y: number;
  Width: number;
  Height: number;
  Style: RedactStyle;
  /** Opacity of a black box, in (0, 1]. */
  Opacity: number;
  /** Blur strength: sigma as a fraction of the box width. */
  Blur: number;
  /** Cloak boxes only: how hard the cloak works. "" for other styles. */
  Level: RedactLevelId | "";
  /** Cloak boxes only: soften the face under the cloak first. */
  FaintBlur: boolean;
  /** Cloak boxes only: another pattern of the same strength; 0 is the default. */
  Variant: number;
}

/** A cloak level on offer, with a rough time per face. */
export interface RedactLevel {
  ID: RedactLevelId;
  EstimateSeconds: number;
}

export type RedactDetection = "suggestions" | "none" | "unavailable";

/** A photo opened from the remembered file list for redaction. */
export interface Redaction {
  SessionID: string;
  /** File name only, for display. */
  Name: string;
  Width: number;
  Height: number;
  /** Base64 JPEG for display only; exports are rendered by Go from the original. */
  Preview: string;
  PreviewWidth: number;
  PreviewHeight: number;
  /** Suggested boxes. */
  Masks: RedactBox[];
  Detection: RedactDetection;
  /** HEIC photos are saved as JPEG. */
  OutputFormat: "jpeg" | "png";
  /** Below these the UI warns that recognition could likely still match the face (measured, not enforced). */
  BlurWarnBelow: number;
  OpacityWarnBelow: number;
  /** Cloak levels on offer, in display order. */
  Levels: RedactLevel[];
  /** Faint-blur sigma as a fraction of the box width, for the live preview. */
  FaintBlur: number;
  /** A copy saved with a cloak is shrunk to this long side, in pixels (smaller photos keep their size). */
  SharingEdge: number;
}

/** One cloak box as it will be saved: the face region of the sharing copy, before and after. */
export interface CloakPreview {
  /** True when Cancel stopped the preview; the rest is empty. */
  Cancelled: boolean;
  /** Base64 JPEGs of the same region, at the size they will be posted. */
  Before: string;
  After: string;
  /** Base64 JPEG: the absolute difference, magnified ChangeGain times; black where unchanged. */
  Change: string;
  ChangeGain: number;
  /** The region in the original photo's pixels. */
  X: number;
  Y: number;
  Width: number;
  Height: number;
}

/** One box of CloakBoxes: its preview, or why it has none. */
export interface CloakBoxResult {
  Preview: CloakPreview;
  /** "" when Preview is set, else "noface", "small" or "other". */
  Reason: "" | "noface" | "small" | "other";
  /** The user-facing message of a failed box. */
  Error: string;
}

/** The answer of CloakBoxes: one result per box, in order. */
export interface CloakBoxes {
  /** True when Cancel stopped the work; Results is empty. */
  Cancelled: boolean;
  Results: CloakBoxResult[];
}

/** A saved redacted copy. Path is "" when the save dialog was cancelled. */
export interface RedactSaved {
  Path: string;
  /** True when Cancel stopped the save: nothing was written and the photo stays open. */
  Cancelled: boolean;
  /** Base64 JPEG decoded from the file as written; may be empty if it could not be read back. */
  Preview: string;
  PreviewWidth: number;
  PreviewHeight: number;
}

/** One face of the original photo and how a simulated upload of the saved copy scored it. */
export interface FaceCheck {
  /** Base64 JPEG of this face in the original (about 64 px); "" when it could not be made. */
  Thumbnail: string;
  /** The face in upright, full-resolution photo pixels. */
  X: number;
  Y: number;
  Width: number;
  Height: number;
  /** The face detector found this face in the uploaded copy. */
  Found: boolean;
  /** Cosine similarity of the recognition model; 0 when not found. */
  Similarity: number;
  /** Found, and similarity at or above the threshold. */
  Match: boolean;
  /** A redaction box was over this face. The fields below describe it and are empty when false. */
  Covered: boolean;
  Style: RedactStyle | "";
  Opacity: number;
  Blur: number;
  Level: RedactLevelId | "";
  FaintBlur: boolean;
}

/** The recognition check of one saved copy. */
export interface RedactCheck {
  /** True when Cancel stopped a check made before saving; nothing else is set. */
  Cancelled: boolean;
  /** The frame the face boxes are measured in. */
  PhotoWidth: number;
  PhotoHeight: number;
  Faces: FaceCheck[];
  /** Model names, so the UI does not hardcode them. */
  Detector: string;
  Recognizer: string;
  /** Similarity at or above which the recognition model takes two faces as one person. */
  Threshold: number;
}

/** One comparison of a face against another photo of the same person. */
export interface RefScore {
  Found: boolean;
  Similarity: number;
  Match: boolean;
}

/** A face compared with another photo of the person, chosen in a native dialog. */
export interface RefCheck {
  /** The dialog was dismissed; nothing else is set. */
  Cancelled: boolean;
  /** A face was found in the other photo. */
  RefFound: boolean;
  /** The original against the other photo. */
  Before: RefScore;
  /** The saved copy against the other photo. */
  After: RefScore;
}

/** One face followed through a video. */
export interface VideoTrack {
  Start: number;
  /** Four numbers per frame from Start: x, y, width, height in video pixels, margin and motion included. */
  Boxes: number[];
  /** One per frame: 0 found by the detector, 1 a short gap filled in, 2 held before or after. */
  Sources: number[];
  Detections: number;
  /** Short, or the detector kept losing it: may not be a face, or a face found only in places. */
  Review: boolean;
  /** The detector was confident; other tracks start turned off as possible faces. */
  Likely: boolean;
  /** Tracks with the same number are one person, matched by face recognition. */
  Person: number;
}

/** An opened video. Frame n starts at n / FrameRate seconds in the preview copy. */
export interface VideoRedaction {
  /** Cancel stopped the scan; nothing else is set. */
  Cancelled: boolean;
  SessionID: string;
  Name: string;
  Width: number;
  Height: number;
  Frames: number;
  FrameRate: number;
  DurationSec: number;
  /** Plays a small copy of the video, frame for frame with Tracks. */
  PreviewURL: string;
  PreviewWidth: number;
  PreviewHeight: number;
  Tracks: VideoTrack[];
}

/** A box the user placed on one frame of a face they added, in video pixels. */
export interface VideoKey {
  Frame: number;
  X: number;
  Y: number;
  Width: number;
  Height: number;
}

/** One face to hide in a saved video. */
export interface VideoFace {
  /** Index in VideoRedaction.Tracks of a found face, or -1 for one the user added. */
  Track: number;
  Keys: VideoKey[];
  Start: number;
  End: number;
  Style: "box" | "blur";
}

/** A saved video. Path is "" when the dialog was dismissed or Cancel stopped it (Cancelled). */
export interface VideoSaved {
  Path: string;
  Cancelled: boolean;
  /** Plays the saved file in the window. */
  PreviewURL: string;
}

/** How one face hidden in a saved video held up, in the order the faces were saved. */
export interface VideoFaceCheck {
  /** Frames checked; 0 when the face could not be located in the original. */
  Frames: number;
  Found: number;
  Matches: number;
  Similarity: number;
  Thumbnail?: string;
}

/** A face the detector still finds in the saved video where no cover hides it. */
export interface VideoVisible {
  Start: number;
  End: number;
  Frame: number;
  X: number;
  Y: number;
  Width: number;
  Height: number;
  Likely: boolean;
  Thumbnail?: string;
}

/** The recognition check of a saved video. */
export interface VideoCheck {
  Cancelled: boolean;
  Faces: VideoFaceCheck[];
  Visible: VideoVisible[];
  Samples: number;
  Detector: string;
  Recognizer: string;
  Threshold: number;
}

export interface Bridge {
  SelectFiles: () => Promise<FileItem[]>;
  AddFiles: () => Promise<FileItem[]>;
  ClearFiles: () => Promise<void>;
  RemoveFile: (index: number) => Promise<FileItem[]>;
  SelectFileOutput: (index: number, preferDoppler: boolean) => Promise<string>;
  ClearFileOutput: (index: number) => Promise<void>;
  Run: (req: RunRequest) => Promise<RunResult>;
  AnalyzePath: (path: string) => Promise<AnalyzeResult>;
  PreviewMedia: (path: string) => Promise<MediaPreview>;
  Cancel: () => Promise<void>;
  ListHistory: () => Promise<HistoryEntry[]>;
  ClearHistory: () => Promise<void>;
  DeleteHistory: (id: string) => Promise<void>;
  RevealPath: (path: string) => Promise<void>;
  /** Sends the position to Photon and returns the nearest address. Call only when the user asks. */
  LookupAddress: (lat: number, lon: number) => Promise<AddressResult>;
  /** Opens OpenStreetMap in the system browser with a marker at the position. */
  OpenMap: (lat: number, lon: number) => Promise<void>;
  ReuseInput: (path: string) => Promise<void>;
  ExportLogs: () => Promise<string>;
  ReadLogs: () => Promise<string>;
  GetLogPolicy: () => Promise<LogPolicy>;
  SetLogPolicy: (policy: Pick<LogPolicy, "RetainDays" | "MaxTotalMB">) => Promise<LogPolicy>;
  PurgeLogs: () => Promise<void>;
  GetVersion: () => Promise<string>;
  Platform: () => Promise<string>;
  SetLocale: (lang: string) => Promise<void>;
  /** Opens the remembered file at index; closes any photo opened before. */
  OpenRedaction: (index: number) => Promise<Redaction>;
  ExportRedaction: (sessionID: string, masks: RedactBox[]) => Promise<RedactSaved>;
  CloseRedaction: (sessionID: string) => Promise<void>;
  /** Computes every cloak box given (three at a time), caching them so a save is instant. */
  CloakBoxes: (sessionID: string, boxes: RedactBox[]) => Promise<CloakBoxes>;
  /** Computes one cloak box as a save would and returns its face region before and after. Takes as long as saving that face. */
  PreviewCloak: (sessionID: string, box: RedactBox) => Promise<CloakPreview>;
  /** Per box: whether a face was found that a cloak can work on. */
  CheckCloak: (sessionID: string, boxes: RedactBox[]) => Promise<boolean[]>;
  /** Scores each face of the original against a copy this session saved (path from ExportRedaction). Takes seconds. */
  /** Opens a native photo dialog and compares one face (index in the last check) of a saved copy with it. */
  CompareRedactionReference: (savedPath: string, faceIndex: number) => Promise<RefCheck>;
  /** The recognition check of what a save would write now, from the open photo and the boxes. Cloaks left over are computed first. */
  CheckRedaction: (sessionID: string, boxes: RedactBox[]) => Promise<RedactCheck>;
  /** Compares one face (index in the last CheckRedaction) with another photo of the person, picked in a native dialog. */
  CompareRedaction: (sessionID: string, boxes: RedactBox[], faceIndex: number) => Promise<RefCheck>;
  CheckRedactionSaved: (path: string) => Promise<RedactCheck>;
  /** Finds and follows the faces in the remembered video at index. Takes minutes; progress stage "detect"; Cancel stops it. */
  OpenVideoRedaction: (index: number) => Promise<VideoRedaction>;
  /** Releases the open video and deletes its preview copy. */
  CloseVideoRedaction: (sessionID: string) => Promise<void>;
  /** Asks where to save, then writes the video with each face hidden. Progress stage "render"; Cancel stops it. */
  SaveVideoRedaction: (sessionID: string, faces: VideoFace[]) => Promise<VideoSaved>;
  /** Checks a video saved from the open one. Progress stage "check"; Cancel stops it. */
  CheckVideoSaved: (path: string) => Promise<VideoCheck>;
}

export interface LogPolicy {
  RetainDays: number;
  MaxTotalMB: number;
  MaxDays: number;
  MaxMB: number;
  MinDays: number;
  MinMB: number;
}

declare global {
  interface Window {
    go?: {
      desktop?: {
        Service?: Bridge;
      };
    };
    runtime?: {
      EventsOn: <T = unknown>(
        event: string,
        callback: (data: T) => void,
      ) => () => void;
    };
  }
}

export {};
