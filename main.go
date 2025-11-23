package main

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/gofiber/fiber/v2/middleware/logger"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// Config berisi konfigurasi aplikasi
type Config struct {
	MinIOEndpoint       string
	MinIOPort           int
	MinIOAccessKey      string
	MinIOSecretKey      string
	MinIOUseSSL         bool
	MinIOBucketName     string
	MinIOExpiryDuration time.Duration
	ServerPort          string
}

var (
	cfg = Config{
		MinIOEndpoint:       "192.168.1.6", // <-- sesuaikan dengan IP MinIO API
		MinIOPort:           9000,          // <-- port S3 API (bukan 9001)
		MinIOAccessKey:      "minioadmin",
		MinIOSecretKey:      "minioadmin123",
		MinIOUseSSL:         false,
		MinIOBucketName:     "audio-bucket", // <-- sesuai bucket di URL kamu
		MinIOExpiryDuration: 24 * time.Hour,
		ServerPort:          ":3000",
	}
	minioClient *minio.Client
)

// VideoInfo berisi informasi tentang video
type VideoInfo struct {
	Filename    string `json:"filename"`
	PublicURL   string `json:"publicUrl"`
	Path        string `json:"path"`
	ApiEndpoint string `json:"apiEndpoint"`
}

// MusicInfo berisi informasi tentang file musik
type MusicInfo struct {
	Filename    string `json:"filename"`
	PublicURL   string `json:"publicUrl"`
	Path        string `json:"path"`
	ApiEndpoint string `json:"apiEndpoint"`
}

// initMinioClient menginisialisasi klien MinIO dan memastikan bucket tersedia
func initMinioClient() error {
	fullEndpoint := fmt.Sprintf("%s:%d", cfg.MinIOEndpoint, cfg.MinIOPort)
	client, err := minio.New(fullEndpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(cfg.MinIOAccessKey, cfg.MinIOSecretKey, ""),
		Secure: cfg.MinIOUseSSL,
	})
	if err != nil {
		return fmt.Errorf("gagal menginisialisasi klien MinIO: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	exists, err := client.BucketExists(ctx, cfg.MinIOBucketName)
	if err != nil {
		return fmt.Errorf("gagal memeriksa keberadaaan bucket: %w", err)
	}
	if !exists {
		if err := client.MakeBucket(ctx, cfg.MinIOBucketName, minio.MakeBucketOptions{}); err != nil {
			return fmt.Errorf("gagal membuat bucket: %w", err)
		}
		log.Printf("Bucket %s berhasil dibuat", cfg.MinIOBucketName)
	}
	minioClient = client
	log.Printf("Terhubung ke MinIO di %s", fullEndpoint)
	return nil
}

// App berisi dependensi aplikasi
type App struct {
	Fiber *fiber.App
}

// NewApp membuat instance App baru
func NewApp() *App {
	app := fiber.New()
	app.Use(logger.New())
	app.Use(cors.New(cors.Config{
		AllowOrigins: "*",
		AllowMethods: "GET, POST, OPTIONS",
		AllowHeaders: "Origin, Content-Type, Accept",
	}))
	return &App{Fiber: app}
}

// handleMusicFrontend menampilkan halaman antarmuka pemutar musik
func handleMusicFrontend(c *fiber.Ctx) error {
	html := `<!DOCTYPE html>
<html>
<head>
    <title>Music Player</title>
    <style>
        body { font-family: Arial; padding: 20px; }
        h1 { color: #333; }
        audio { width: 100%; margin-top: 20px; }
    </style>
</head>
<body>
    <h1>Selamat datang di Music Player</h1>
    <p>Pilih lagu dari daftar atau gunakan API untuk mendapatkan URL.</p>
    <audio controls>
        <source src="" type="audio/mp3">
        Browser Anda tidak mendukung elemen audio.
    </audio>
</body>
</html>`
	return c.SendString(html)
}

// setupMusicRoutes menyiapkan semua rute terkait musik
func setupMusicRoutes(app *App) {
	api := app.Fiber.Group("/api")
	api.Get("/musics", handleListMusics)
	api.Get("/musics/url", handleGetMusicURL)
	api.Get("/musics/info", handleGetMusicInfo)

	app.Fiber.Get("/music-player", handleMusicFrontend)
}

func handleListMusics(c *fiber.Ctx) error {
	musics, err := listMusics()
	if err != nil {
		return c.Status(500).JSON(fiber.Map{
			"error": fmt.Sprintf("Error menampilkan daftar musik: %v", err),
		})
	}
	return c.JSON(fiber.Map{"musics": musics})
}

func handleGetMusicURL(c *fiber.Ctx) error {
	filename := c.Query("filename")
	if filename == "" {
		return c.Status(400).JSON(fiber.Map{
			"error": "Nama file diperlukan",
		})
	}
	url := getPublicURL(filename)
	return c.JSON(fiber.Map{
		"filename":  filename,
		"publicUrl": url,
	})
}

func handleGetMusicInfo(c *fiber.Ctx) error {
	filename := c.Query("filename")
	if filename == "" {
		return c.Status(400).JSON(fiber.Map{
			"error": "Nama file diperlukan",
		})
	}
	url := getPublicURL(filename)
	host := c.Hostname()
	scheme := "http"
	if c.Protocol() == "https" {
		scheme = "https"
	}
	port := cfg.ServerPort
	if port == ":80" || port == ":443" {
		port = ""
	}
	apiEndpoint := fmt.Sprintf("%s://%s%s/api/musics/url?filename=%s", scheme, host, port, filename)
	path := fmt.Sprintf("/%s/%s", cfg.MinIOBucketName, filename)

	return c.JSON(MusicInfo{
		Filename:    filename,
		PublicURL:   url,
		Path:        path,
		ApiEndpoint: apiEndpoint,
	})
}

func listMusics() ([]string, error) {
	var musics []string
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	for object := range minioClient.ListObjects(ctx, cfg.MinIOBucketName, minio.ListObjectsOptions{
		Recursive: true,
	}) {
		if object.Err != nil {
			return nil, object.Err
		}
		if isMusicFile(object.Key) {
			musics = append(musics, object.Key)
		}
	}
	return musics, nil
}

func isMusicFile(filename string) bool {
	extensions := []string{".mp3", ".wav", ".ogg", ".flac", ".aac", ".m4a"}
	for _, ext := range extensions {
		if strings.HasSuffix(strings.ToLower(filename), ext) {
			return true
		}
	}
	return false
}

func main() {
	if err := initMinioClient(); err != nil {
		log.Fatalf("Inisialisasi MinIO gagal: %v", err)
	}

	app := NewApp()
	setupRoutes(app)
	setupMusicRoutes(app)

	log.Printf("Server berjalan di port %s", cfg.ServerPort)
	if err := app.Fiber.Listen(cfg.ServerPort); err != nil {
		log.Fatalf("Server gagal dimulai: %v", err)
	}
}

func setupRoutes(app *App) {
	api := app.Fiber.Group("/api")
	api.Get("/status", handleStatus)
	api.Get("/videos", handleListVideos)
	api.Get("/videos/url", handleGetVideoURL)
	api.Get("/videos/info", handleGetVideoInfo)

	app.Fiber.Get("/", handleFrontend)
	app.Fiber.Get("/video-player", handleFrontend)
}

func handleStatus(c *fiber.Ctx) error {
	return c.JSON(fiber.Map{
		"status":          "ok",
		"message":         "Server sedang berjalan",
		"minioConnection": "Berhasil terhubung",
	})
}

func handleListVideos(c *fiber.Ctx) error {
	videos, err := listVideos()
	if err != nil {
		return c.Status(500).JSON(fiber.Map{
			"error": fmt.Sprintf("Error menampilkan daftar video: %v", err),
		})
	}
	return c.JSON(fiber.Map{"videos": videos})
}

func handleGetVideoURL(c *fiber.Ctx) error {
	filename := c.Query("filename")
	if filename == "" {
		return c.Status(400).JSON(fiber.Map{
			"error": "Nama file diperlukan",
		})
	}
	url := getPublicURL(filename)
	return c.JSON(fiber.Map{
		"filename":  filename,
		"publicUrl": url,
	})
}

func handleGetVideoInfo(c *fiber.Ctx) error {
	filename := c.Query("filename")
	if filename == "" {
		return c.Status(400).JSON(fiber.Map{
			"error": "Nama file diperlukan",
		})
	}
	url := getPublicURL(filename)
	host := c.Hostname()
	scheme := "http"
	if c.Protocol() == "https" {
		scheme = "https"
	}
	port := cfg.ServerPort
	if port == ":80" || port == ":443" {
		port = ""
	}
	apiEndpoint := fmt.Sprintf("%s://%s%s/api/videos/url?filename=%s", scheme, host, port, filename)
	path := fmt.Sprintf("/%s/%s", cfg.MinIOBucketName, filename)

	videoInfo := VideoInfo{
		Filename:    filename,
		PublicURL:   url,
		Path:        path,
		ApiEndpoint: apiEndpoint,
	}
	return c.JSON(videoInfo)
}

func handleFrontend(c *fiber.Ctx) error {
	html := `<!DOCTYPE html>
    <html>
    <head>
        <title>MinIO Video Dashboard</title>
        <meta name="viewport" content="width=device-width, initial-scale=1.0">
        <style>
            * {
                box-sizing: border-box;
                margin: 0;
                padding: 0;
            }
            
            body {
                font-family: 'Segoe UI', Tahoma, Geneva, Verdana, sans-serif;
                background-color: #f8f9fa;
                color: #343a40;
                line-height: 1.6;
                overflow-x: hidden;
            }
            
            /* Layout */
            .container {
                display: flex;
                min-height: 100vh;
            }
            
            /* Sidebar */
            .sidebar {
                width: 280px;
                background-color: #343a40;
                color: #fff;
                padding: 20px;
                overflow-y: auto;
                transition: all 0.3s;
                flex-shrink: 0;
            }
            
            .sidebar-header {
                padding: 10px 0;
                border-bottom: 1px solid rgba(255, 255, 255, 0.1);
                margin-bottom: 20px;
            }
            
            .sidebar-header h2 {
                font-size: 1.5rem;
                color: #fff;
                margin-bottom: 5px;
            }
            
            .status-indicator {
                display: inline-block;
                width: 10px;
                height: 10px;
                border-radius: 50%;
                background-color: #28a745;
                margin-right: 5px;
            }
            
            .status-text {
                font-size: 0.9rem;
                color: #adb5bd;
            }
            
            .video-list-container {
                margin-top: 20px;
            }
            
            .video-list-header {
                display: flex;
                justify-content: space-between;
                align-items: center;
                margin-bottom: 15px;
            }
            
            .video-list-title {
                font-size: 1.2rem;
                font-weight: 500;
            }
            
            .refresh-btn {
                background-color: #434b56;
                color: #fff;
                border: none;
                padding: 6px 12px;
                border-radius: 4px;
                cursor: pointer;
                font-size: 0.9rem;
                display: flex;
                align-items: center;
                transition: all 0.2s;
            }
            
            .refresh-btn:hover {
                background-color: #495057;
            }
            
            .refresh-icon {
                margin-right: 5px;
            }
            
            .video-list {
                max-height: 500px;
                overflow-y: auto;
                border-radius: 4px;
                background-color: #2c3136;
                padding: 5px;
            }
            
            .video-item {
                padding: 10px;
                margin-bottom: 5px;
                border-radius: 4px;
                background-color: #212529;
                cursor: pointer;
                transition: all 0.2s;
                white-space: nowrap;
                overflow: hidden;
                text-overflow: ellipsis;
            }
            
            .video-item:hover {
                background-color: #495057;
            }
            
            .video-item.active {
                background-color: #007bff;
                color: #fff;
            }
            
            /* Main Content */
            .main-content {
                flex-grow: 1;
                padding: 20px;
                overflow-y: auto;
            }
            
            .page-header {
                display: flex;
                justify-content: space-between;
                align-items: center;
                margin-bottom: 20px;
                padding-bottom: 10px;
                border-bottom: 1px solid #dee2e6;
            }
            
            .page-title {
                font-size: 1.8rem;
                font-weight: 600;
                color: #343a40;
            }
            
            /* Navigation Bar */
            .nav-bar {
                display: flex;
                margin-bottom: 20px;
                background-color: #fff;
                border-radius: 8px;
                box-shadow: 0 2px 10px rgba(0, 0, 0, 0.05);
                overflow: hidden;
            }
            
            .nav-link {
                padding: 15px 20px;
                color: #495057;
                text-decoration: none;
                font-weight: 500;
                transition: all 0.2s;
            }
            
            .nav-link:hover {
                background-color: #f8f9fa;
            }
            
            .nav-link.active {
                background-color: #007bff;
                color: #fff;
            }
            
            /* Video Player */
            .player-container {
                background-color: #fff;
                border-radius: 8px;
                box-shadow: 0 2px 10px rgba(0, 0, 0, 0.05);
                padding: 20px;
                margin-bottom: 20px;
            }
            
            #videoPlayer {
                width: 100%;
                max-height: 450px;
                border-radius: 4px;
                background-color: #000;
            }
            
            /* Info Cards */
            .info-container {
                display: grid;
                grid-template-columns: repeat(auto-fill, minmax(350px, 1fr));
                gap: 20px;
                margin-top: 20px;
            }
            
            .info-card {
                background-color: #fff;
                border-radius: 8px;
                box-shadow: 0 2px 10px rgba(0, 0, 0, 0.05);
                padding: 20px;
                position: relative;
            }
            
            .info-card-header {
                display: flex;
                align-items: center;
                margin-bottom: 15px;
            }
            
            .info-card-icon {
                width: 24px;
                height: 24px;
                background-color: #f8f9fa;
                border-radius: 50%;
                display: flex;
                align-items: center;
                justify-content: center;
                margin-right: 10px;
            }
            
            .info-card-title {
                font-size: 1rem;
                font-weight: 600;
                color: #495057;
            }
            
            .url-container {
                position: relative;
                margin-bottom: 10px;
            }
            
            .url-text {
                padding: 10px;
                background-color: #f8f9fa;
                border: 1px solid #dee2e6;
                border-radius: 4px;
                font-family: 'Courier New', monospace;
                font-size: 0.9rem;
                color: #495057;
                width: 100%;
                height: 42px;
                white-space: nowrap;
                overflow-x: auto;
                overflow-y: hidden;
            }
            
            .url-text::-webkit-scrollbar {
                height: 5px;
            }
            
            .url-text::-webkit-scrollbar-track {
                background: #f1f1f1;
                border-radius: 4px;
            }
            
            .url-text::-webkit-scrollbar-thumb {
                background: #c1c1c1;
                border-radius: 4px;
            }
            
            .copy-btn {
                position: absolute;
                right: 10px;
                top: 50%;
                transform: translateY(-50%);
                background-color: #007bff;
                color: #fff;
                border: none;
                padding: 6px 12px;
                border-radius: 4px;
                cursor: pointer;
                font-size: 0.9rem;
                z-index: 10;
                transition: all 0.2s;
            }
            
            .copy-btn:hover {
                background-color: #0069d9;
            }
            
            .copy-success {
                background-color: #28a745;
            }
            
            .hidden {
                display: none;
            }
            
            /* Placeholder */
            .placeholder {
                display: flex;
                flex-direction: column;
                align-items: center;
                justify-content: center;
                padding: 50px;
                text-align: center;
                color: #6c757d;
                background-color: #fff;
                border-radius: 8px;
                box-shadow: 0 2px 10px rgba(0, 0, 0, 0.05);
            }
            
            .placeholder-icon {
                font-size: 3rem;
                margin-bottom: 20px;
                color: #adb5bd;
            }
            
            .placeholder-text {
                font-size: 1.2rem;
                margin-bottom: 20px;
            }
            
            .placeholder-btn {
                background-color: #007bff;
                color: #fff;
                border: none;
                padding: 10px 20px;
                border-radius: 4px;
                cursor: pointer;
                font-size: 1rem;
                transition: all 0.2s;
            }
            
            .placeholder-btn:hover {
                background-color: #0069d9;
            }
            
            /* Responsive */
            @media (max-width: 768px) {
                .container {
                    flex-direction: column;
                }
                
                .sidebar {
                    width: 100%;
                    max-height: 300px;
                }
                
                .info-container {
                    grid-template-columns: 1fr;
                }
            }
        </style>
    </head>
    <body>
        <div class="container">
            <!-- Sidebar -->
            <div class="sidebar">
                <div class="sidebar-header">
                    <h2>MinIO Dashboard</h2>
                    <div>
                        <span class="status-indicator"></span>
                        <span class="status-text">Berhasil terhubung</span>
                    </div>
                </div>
                
                <div class="video-list-container">
                    <div class="video-list-header">
                        <span class="video-list-title">Daftar Video</span>
                        <button class="refresh-btn" onclick="fetchVideos()">
                            <span class="refresh-icon">↻</span> Muat
                        </button>
                    </div>
                    
                    <div id="videoList" class="video-list">
                        <div class="video-item">Pilih "Muat" untuk menampilkan video</div>
                    </div>
                </div>
            </div>
            
            <!-- Main Content -->
            <div class="main-content">
                <div class="page-header">
                    <h1 class="page-title">Video Player</h1>
                    
                    <!-- Navigasi menuju music player -->
                    <div class="nav-bar">
                        <a href="/video-player" class="nav-link active">Video Player</a>
                        <a href="/utils/audio.go" class="nav-link">Music Player</a>
                    </div>
                </div>
                
                <div id="mainContentArea">
                    <!-- Placeholder content -->
                    <div class="placeholder" id="placeholderContent">
                        <div class="placeholder-icon">🎬</div>
                        <div class="placeholder-text">Pilih video dari sidebar untuk memulai</div>
                        <button class="placeholder-btn" onclick="fetchVideos()">Muat Daftar Video</button>
                    </div>
                    
                    <!-- Video Player -->
                    <div class="player-container hidden" id="playerContainer">
                        <video id="videoPlayer" controls></video>
                    </div>
                    
                    <!-- Video Info -->
                    <div class="info-container hidden" id="videoInfo">
                        <!-- API URL -->
                        <div class="info-card">
                            <div class="info-card-header">
                                <div class="info-card-icon">🔗</div>
                                <div class="info-card-title">URL API</div>
                            </div>
                            <div class="url-container">
                                <div id="apiUrl" class="url-text"></div>
                                <button onclick="copyToClipboard('apiUrl')" class="copy-btn">Salin</button>
                            </div>
                        </div>
                        
                        <!-- Public URL -->
                        <div class="info-card">
                            <div class="info-card-header">
                                <div class="info-card-icon">🔐</div>
                                <div class="info-card-title">URL Video Public</div>
                            </div>
                            <div class="url-container">
                                <div id="publicUrl" class="url-text"></div>
                                <button onclick="copyToClipboard('publicUrl')" class="copy-btn">Salin</button>
                            </div>
                        </div>
                        
                        <!-- Path -->
                        <div class="info-card">
                            <div class="info-card-header">
                                <div class="info-card-icon">📁</div>
                                <div class="info-card-title">Path Video</div>
                            </div>
                            <div class="url-container">
                                <div id="pathUrl" class="url-text"></div>
                                <button onclick="copyToClipboard('pathUrl')" class="copy-btn">Salin</button>
                            </div>
                        </div>
                    </div>
                </div>
            </div>
        </div>
        
        <script>
            // Set active item in video list
            function setActiveVideo(element) {
                // Remove active class from all items
                const items = document.querySelectorAll('.video-item');
                items.forEach(item => item.classList.remove('active'));
                
                // Add active class to clicked item
                if (element) {
                    element.classList.add('active');
                }
            }
            
            function fetchVideos() {
                fetch('/api/videos')
                    .then(response => response.json())
                    .then(data => {
                        const videoListDiv = document.getElementById('videoList');
                        videoListDiv.innerHTML = '';
                        
                        if (data.videos && data.videos.length > 0) {
                            data.videos.forEach(video => {
                                const item = document.createElement('div');
                                item.className = 'video-item';
                                item.textContent = video;
                                item.onclick = function() {
                                    setActiveVideo(this);
                                    loadVideo(video);
                                };
                                videoListDiv.appendChild(item);
                            });
                        } else {
                            videoListDiv.innerHTML = '<div class="video-item">Tidak ada video yang ditemukan</div>';
                        }
                    })
                    .catch(error => {
                        console.error('Error:', error);
                        document.getElementById('videoList').innerHTML = '<div class="video-item">Error memuat video</div>';
                    });
            }

            function loadVideo(filename) {
                // Sembunyikan placeholder dan tampilkan player
                document.getElementById('placeholderContent').classList.add('hidden');
                document.getElementById('playerContainer').classList.remove('hidden');
                
                // Muat video untuk diputar
                fetch('/api/videos/url?filename=' + encodeURIComponent(filename))
                    .then(response => response.json())
                    .then(data => {
                        const videoPlayer = document.getElementById('videoPlayer');
                        videoPlayer.src = data.publicUrl;
                        videoPlayer.load();
                        videoPlayer.play();
                        
                        // Ambil informasi tambahan untuk ditampilkan
                        fetchVideoInfo(filename);
                    })
                    .catch(error => {
                        console.error('Error memuat video:', error);
                        alert('Error memuat video.');
                    });
            }
            
            function fetchVideoInfo(filename) {
                fetch('/api/videos/info?filename=' + encodeURIComponent(filename))
                    .then(response => response.json())
                    .then(data => {
                        // Tampilkan kotak informasi
                        document.getElementById('videoInfo').classList.remove('hidden');
                        
                        // Isi elemen dengan URL dan path
                        document.getElementById('apiUrl').textContent = data.apiEndpoint;
                        document.getElementById('publicUrl').textContent = data.publicUrl;
                        document.getElementById('pathUrl').textContent = data.path;
                    })
                    .catch(error => {
                        console.error('Error memuat informasi video:', error);
                    });
            }
            
            function copyToClipboard(elementId) {
                const text = document.getElementById(elementId).textContent;
                navigator.clipboard.writeText(text)
                    .then(() => {
                        const button = document.getElementById(elementId).nextElementSibling;
                        button.textContent = 'Tersalin!';
                        button.classList.add('copy-success');
                        
                        setTimeout(() => {
                            button.textContent = 'Salin';
                            button.classList.remove('copy-success');
                        }, 2000);
                    })
                    .catch(err => {
                        console.error('Error menyalin teks: ', err);
                        alert('Gagal menyalin teks.');
                    });
            }
        </script>
    </body>
    </html>`
	return c.Type("html").SendString(html)
}

func listVideos() ([]string, error) {
	var videos []string
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	for object := range minioClient.ListObjects(ctx, cfg.MinIOBucketName, minio.ListObjectsOptions{
		Recursive: true,
	}) {
		if object.Err != nil {
			return nil, object.Err
		}
		if isVideoFile(object.Key) {
			videos = append(videos, object.Key)
		}
	}
	return videos, nil
}

func isVideoFile(filename string) bool {
	extensions := []string{".mp4", ".mov", ".webm", ".avi", ".mkv", ".wmv", ".flv", ".m4v"}
	for _, ext := range extensions {
		if strings.HasSuffix(strings.ToLower(filename), ext) {
			return true
		}
	}
	return false
}

func getPublicURL(filename string) string {
	scheme := "http"
	if cfg.MinIOUseSSL {
		scheme = "https"
	}
	return fmt.Sprintf("%s://%s:%d/%s/%s", scheme, cfg.MinIOEndpoint, cfg.MinIOPort, cfg.MinIOBucketName, filename)
}
